// SPDX-License-Identifier: GPL-3.0-only

// Package accounts owns guest identity and credential rules. It knows nothing
// about transport encryption, replay caches, HTTP hosting or a game database.
package accounts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

var (
	ErrConflict    = errors.New("identity reservation conflict")
	ErrNotFound    = errors.New("account unavailable")
	ErrCredentials = errors.New("invalid account credentials")
	// ErrInvalidVSToken distinguishes rejected saved logins from session admission failures.
	ErrInvalidVSToken = fmt.Errorf("saved login: %w", ErrCredentials)
	ErrFrozen         = errors.New("account frozen")
)

// OTPLifetime is an absolute lifetime, not extended by validation or activity.
const OTPLifetime = 30 * 24 * time.Hour

type Account struct {
	PVID      uint32
	AppCode   string
	Nickname  string
	CreatedAt time.Time
}

// Record is private repository state, never a public response. Custom adapters
// must protect OTP at rest and make Insert reserve the ID atomically forever.
type Record struct {
	Account      Account
	VSHash       [32]byte   `json:"-"`
	OTP          string     `json:"-"`
	OTPExpiresAt time.Time  `json:"-"`
	LoginAt      time.Time  `json:"-"` // Successful authentication time supplied to repository statistics.
	Epoch        int64      `json:"-"`
	Frozen       bool       `json:"-"`
	ResumeAt     *time.Time `json:"-"`
}
type Repository interface {
	Insert(context.Context, Record) error
	Lookup(context.Context, uint32) (Record, error)
	// RotateOTP atomically replaces the current game login, conditional
	// on the supplied login verifier still being current. Last commit wins.
	RotateOTP(context.Context, Record) error
	Ping(context.Context) error
}
type Service struct {
	// GameApps maps additional worlds to operator-approved game codes. Unlisted
	// worlds use DefaultApp. A form field alone cannot opt into another game.
	DefaultApp        string
	GameApps          map[int32]string
	PlatformExclusive bool
	Repo              Repository
	Now               func() time.Time
	// OTPTTL defaults to OTPLifetime when zero. Issued expiries are persisted.
	OTPTTL time.Duration
}
type Login struct {
	Account Account
	VSToken string
	OTP     string
}

func (s Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC().Truncate(time.Second)
	}
	return time.Now().UTC().Truncate(time.Second)
}

func (s Service) otpExpiry(now time.Time) (time.Time, error) {
	ttl := s.OTPTTL
	if ttl == 0 {
		ttl = OTPLifetime
	}
	if ttl < time.Second || ttl%time.Second != 0 {
		return time.Time{}, errors.New("OTP lifetime must be positive whole seconds")
	}
	return now.Add(ttl), nil
}

func secret() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(raw[:]), nil
}

// Register always creates a new identity. Device IDs do not restore an account;
// transport's explicit RegisterGuest replay guard owns same-context retries.
func (s Service) Register(ctx context.Context, app string) (Login, error) {
	if s.DefaultApp != "" && s.WorldApp(SelectedServer(ctx)) != app {
		return Login{}, ErrCredentials
	}
	for attempt := 0; attempt < 16; attempt++ {
		var raw [4]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return Login{}, err
		}
		id := binary.BigEndian.Uint32(raw[:])
		if id == 0 {
			continue
		}
		vs, err := secret()
		if err != nil {
			return Login{}, err
		}
		otp, err := secret()
		if err != nil {
			return Login{}, err
		}
		now := s.now()
		expires, err := s.otpExpiry(now)
		if err != nil {
			return Login{}, err
		}
		account := Account{PVID: id, AppCode: app, Nickname: fmt.Sprintf("Guest%d", id), CreatedAt: now.Truncate(time.Second)}
		err = s.Repo.Insert(ctx, Record{Account: account, VSHash: sha256.Sum256([]byte(vs)), OTP: otp, OTPExpiresAt: expires})
		if errors.Is(err, ErrConflict) {
			continue
		}
		if err != nil {
			return Login{}, err
		}
		return Login{account, vs, otp}, nil
	}
	return Login{}, errors.New("unable to reserve a unique identity")
}

// Authenticate echoes the submitted vs_token after validation. Rotating it on
// every login conflicts with the client's comparison against its saved token.
// A successful login replaces the active credential within its configured
// exclusivity scope. Failed credential checks leave active sessions intact.
func (s Service) Authenticate(ctx context.Context, app string, id uint32, token string) (Login, error) {
	record, err := s.verifiedLogin(ctx, app, id, token)
	if err != nil {
		return Login{}, err
	}
	otp, err := secret()
	if err != nil {
		return Login{}, err
	}
	expires, err := s.otpExpiry(s.now())
	if err != nil {
		return Login{}, err
	}
	record.OTP, record.OTPExpiresAt = otp, expires
	record.LoginAt = s.now()
	if s.DefaultApp != "" && s.WorldApp(SelectedServer(ctx)) != app {
		return Login{}, ErrCredentials
	}
	if s.PlatformExclusive {
		ctx = context.WithValue(ctx, exclusiveKey{}, true)
	}
	if err = s.Repo.RotateOTP(ctx, record); err != nil {
		return Login{}, err
	}
	return Login{record.Account, token, otp}, nil
}

// VerifyCredential checks account ownership without issuing or rotating OTP.
// It is used only for authenticated denial notices, never to authorize gameplay.
func (s Service) VerifyCredential(ctx context.Context, app string, id uint32, token string) (Account, error) {
	record, e := s.lookup(ctx, app, id)
	if e != nil {
		return Account{}, e
	}
	hash := sha256.Sum256([]byte(token))
	if record.Account.AppCode != app || subtle.ConstantTimeCompare(hash[:], record.VSHash[:]) != 1 {
		return Account{}, ErrCredentials
	}
	return record.Account, nil
}

// ValidateOTP supplies the account authority's game-credential rule without
// exposing an extra public HTTP endpoint in this initial two-handler release.
func (s Service) ValidateOTP(ctx context.Context, app string, id uint32, otp string) error {
	record, err := s.lookup(ctx, app, id)
	if errors.Is(err, ErrNotFound) {
		return ErrCredentials
	}
	if err != nil {
		return err
	}
	if record.Frozen && (record.ResumeAt == nil || s.now().Before(*record.ResumeAt)) {
		return ErrFrozen
	}
	want := sha256.Sum256([]byte(record.OTP))
	got := sha256.Sum256([]byte(otp))
	if record.Account.AppCode != app || !s.now().Before(record.OTPExpiresAt) || subtle.ConstantTimeCompare(want[:], got[:]) != 1 {
		return ErrCredentials
	}
	return nil
}

// ServerSelection carries only the validated registry ID, never a device identity.
// Repositories persist this in the same transaction as a successful login.
type selectionKey struct{}

func WithServerSelection(ctx context.Context, id int32) context.Context {
	return context.WithValue(ctx, selectionKey{}, id)
}
func SelectedServer(ctx context.Context) int32 { v, _ := ctx.Value(selectionKey{}).(int32); return v }

// ValidateLogin checks credentials and account eligibility without issuing an OTP.
func (s Service) ValidateLogin(ctx context.Context, app string, id uint32, token string) error {
	_, err := s.verifiedLogin(ctx, app, id, token)
	return err
}
func (s Service) verifiedLogin(ctx context.Context, app string, id uint32, token string) (Record, error) {
	record, err := s.lookup(ctx, app, id)
	if errors.Is(err, ErrNotFound) {
		return Record{}, ErrInvalidVSToken
	}
	if err != nil {
		return Record{}, err
	}
	hash := sha256.Sum256([]byte(token))
	if record.Account.AppCode != app || subtle.ConstantTimeCompare(hash[:], record.VSHash[:]) != 1 {
		return Record{}, ErrInvalidVSToken
	}
	if record.Frozen && (record.ResumeAt == nil || s.now().Before(*record.ResumeAt)) {
		return Record{}, ErrFrozen
	}
	return record, nil
}
