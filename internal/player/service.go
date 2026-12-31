// SPDX-License-Identifier: GPL-3.0-only
// Package player coordinates linked identities and PV-owned privacy requests.
// Game databases remain independent; private erasure tasks require configured consumers.
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/exportsign"
	"blustone-platformv/internal/mailbox"
	"blustone-platformv/internal/nicknames"
	"blustone-platformv/internal/pushoptions"
	"blustone-platformv/internal/region"
	"blustone-platformv/internal/registry"
	"blustone-platformv/internal/storage"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

var ErrNotLinked = errors.New("Discord identity is not linked")

type Identity struct {
	PreferredWorld       *int32    `json:"preferred_world_id,omitempty"`
	PVID                 uint32    `json:"pvid"`
	DiscordID            string    `json:"discord_id"`
	Token                string    `json:"-"`
	Initial              bool      `json:"-"`
	StoredToken          string    `json:"credential,omitempty"`
	AvatarHash           string    `json:"avatar_hash,omitempty"`
	Photo                string    `json:"photo,omitempty"`
	Photo512             string    `json:"photo_512,omitempty"`
	PhotoRevision        int64     `json:"photo_revision"`
	LinkedAt             time.Time `json:"linked_at"`
	DiscordName          string    `json:"discord_display_name"`
	DiscordDiscriminator string    `json:"discord_discriminator,omitempty"`
	DisplayNameOverride  *string   `json:"display_name_override"`
}
type Visit struct {
	ServerID int32     `json:"server_id"`
	FirstAt  time.Time `json:"first_at"`
	LastAt   time.Time `json:"last_at"`
}

// External preserves the shape of older persisted requests. Current privacy
// operations are PV-only, and change normalizes this list to empty on load.
type External struct {
	ServerID int32  `json:"server_id"`
	Status   string `json:"status"`
}
type Request struct {
	DeleteAt    *time.Time  `json:"delete_at,omitempty"`
	CancelHash  string      `json:"cancel_hash,omitempty"`
	CancelCode  string      `json:"-"`
	PriorFrozen bool        `json:"prior_frozen,omitempty"`
	PriorResume *int64      `json:"prior_resume,omitempty"`
	Collection  *Collection `json:"collection,omitempty"`

	Job          string            `json:"job,omitempty"`
	ID           string            `json:"id"`
	Actor        string            `json:"-"`
	Owner        string            `json:"owner"`
	PVID         uint32            `json:"pvid"`
	Kind         string            `json:"kind"`
	CreatedAt    time.Time         `json:"created_at"`
	PVStatus     string            `json:"pv_status"`
	RegistryDone bool              `json:"registry_done"`
	External     []External        `json:"external"`
	Export       json.RawMessage   `json:"export,omitempty"`
	SignedExport json.RawMessage   `json:"signed_export,omitempty"`
	Services     []ServiceProgress `json:"service_messages,omitempty"`
}
type Receipt struct {
	Hash   string          `json:"hash"`
	Result json.RawMessage `json:"result"`
	At     time.Time       `json:"at"`
}
type Attempt struct {
	WebAlias      string          `json:"web_alias,omitempty"`
	ReturnBrowser string          `json:"return_browser,omitempty"`
	Completion    json.RawMessage `json:"completion,omitempty"`
	Locale        string          `json:"locale,omitempty"`
	Expires       time.Time       `json:"expires"`
	Browser       string          `json:"browser"`
	LinkPVID      uint32          `json:"link_pvid"`
	LinkEpoch     int64           `json:"link_epoch"`
	DiscordID     string          `json:"discord_id"`
	Verifier      string          `json:"verifier"`
}
type State struct {
	Web      map[string]webLogin `json:"web,omitempty"`
	Links    map[string]Identity `json:"links"`
	Requests map[string]Request  `json:"requests"`
	Receipts map[string]Receipt  `json:"receipts"`
	Attempts map[string]Attempt  `json:"attempts"`
}

// Service coordinates player documents with account transactions. Registry
// erasure and filesystem cleanup have separate durability boundaries; pending
// deletion requests bridge those boundaries and survive process restarts.
type Service struct {
	PVSupportRecipients  map[string]bool
	Web                  WebPolicy
	DeletionGrace        time.Duration
	Chat                 *GameChat
	VisitorWeights       ActivityWeights
	CheckVisitors        visitorCheck
	PlatformMandaEnabled bool
	Mail                 *mailbox.Service
	ExportWindow         time.Duration
	RecordWorlds         []int32
	HonorWorld           int32
	Privacy              *PrivacyQueues
	// ProfileOrigin separates public image URLs from browser/account origins.
	ProfileOrigin  string
	PhotoPublisher interface {
		Put(context.Context, string, string) error
		Delete(context.Context, string) error
	}
	Nicknames                                              *nicknames.Policy
	Store                                                  *storage.SQLite
	Accounts                                               accounts.Service
	Registry                                               *registry.Service
	PublicURL, LoginURL, SupportContact, PhotoDir, AppCode string
	Now                                                    func() time.Time
	Retention                                              time.Duration
	Publisher, BroadcastPublisher                          *NoticePublisher
	NotificationTTL, NotificationLead                      time.Duration
	Messages                                               *MessageSubscriptions
	MessageRetention                                       time.Duration
	ExportSigner                                           *exportsign.Signer
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}
func token() (string, error) {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func credential() (string, error) {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return base64.StdEncoding.EncodeToString(b), nil
}
func digest(v string) string {
	h := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// change loads and saves the encrypted player document inside the same SQLite
// transaction as fn's account updates. Returning an error rolls back both.
func (s *Service) change(ctx context.Context, fn func(*State, *sql.Tx) error) error {
	return s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		b, e := s.Store.ReadDocument(ctx, tx, "players-v1")
		if e != nil {
			return e
		}
		original := b
		st := State{Links: map[string]Identity{}, Requests: map[string]Request{}, Receipts: map[string]Receipt{}, Attempts: map[string]Attempt{}}
		if len(b) > 0 {
			if e = json.Unmarshal(b, &st); e != nil {
				return e
			}
		}
		// Unknown retired queue fields are discarded by decoding into this model;
		// old partner progress must not appear as active work after the upgrade.
		for key, request := range st.Requests {
			request.External = []External{}
			st.Requests[key] = request
		}
		if e = fn(&st, tx); e != nil {
			return e
		}
		b, e = json.Marshal(st)
		if e != nil {
			return e
		}
		// Read-only validation/metadata lookups must not rewrite the encrypted blob.
		if bytes.Equal(original, b) {
			return nil
		}
		return s.Store.WriteDocument(ctx, tx, "players-v1", b)
	})
}
func (s *Service) Linked(ctx context.Context, actor string) (Identity, error) {
	var v Identity
	e := s.change(ctx, func(st *State, _ *sql.Tx) error {
		var ok bool
		v, ok = st.Links[actor]
		if !ok {
			return ErrNotLinked
		}
		return nil
	})
	v.Token = v.StoredToken
	v.StoredToken = ""
	return v, e
}
func (s *Service) ProfileURL(ctx context.Context, pvid uint32) (string, error) {
	var photo string
	e := s.change(ctx, func(st *State, _ *sql.Tx) error {
		for _, v := range st.Links {
			if v.PVID == pvid {
				photo = v.Photo
				break
			}
		}
		return nil
	})
	return s.profileURL(Identity{Photo: photo}), e
}
func visits(ctx context.Context, tx *sql.Tx, id uint32) ([]Visit, error) {
	rows, e := tx.QueryContext(ctx, "SELECT server_id,first_at,last_at FROM account_visits WHERE pvid=? ORDER BY server_id", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	result := []Visit{}
	for rows.Next() {
		var v Visit
		var a, b int64
		if e = rows.Scan(&v.ServerID, &a, &b); e != nil {
			return nil, e
		}
		v.FirstAt = time.Unix(a, 0).UTC()
		v.LastAt = time.Unix(b, 0).UTC()
		result = append(result, v)
	}
	return result, rows.Err()
}

// Command receipts are durable and scoped to actor+key+exact request bytes.
// Reusing a key for different content refuses the mutation rather than guessing.
func (s *Service) Command(ctx context.Context, actor, key, fingerprint string, fn func(*State, *sql.Tx) (any, error)) (json.RawMessage, bool, error) {
	var out json.RawMessage
	replayed := false
	e := s.change(ctx, func(st *State, tx *sql.Tx) error {
		now := s.now()
		for k, r := range st.Receipts {
			if now.Sub(r.At) > 7*24*time.Hour {
				delete(st.Receipts, k)
			}
		}
		k := actor + ":" + key
		if r, ok := st.Receipts[k]; ok {
			if r.Hash != fingerprint {
				return fmt.Errorf("idempotency_conflict")
			}
			out = r.Result
			replayed = true
			return nil
		}
		result, e := fn(st, tx)
		if e != nil {
			return e
		}
		out, e = json.Marshal(result)
		if e != nil {
			return e
		}
		st.Receipts[k] = Receipt{fingerprint, out, now}
		return nil
	})
	return out, replayed, e
}

func (s *Service) Revoke(ctx context.Context, tx *sql.Tx, st *State, actor string) error {
	v, ok := st.Links[actor]
	if !ok {
		return ErrNotLinked
	}
	secret, e := credential()
	if e != nil {
		return e
	}
	h := sha256.Sum256([]byte(secret))
	if e = s.Store.SetCredentials(ctx, tx, v.PVID, h[:]); e != nil {
		return e
	}
	v.StoredToken = secret
	st.Links[actor] = v
	return nil
}
func (s *Service) Freeze(ctx context.Context, tx *sql.Tx, id uint32, enabled bool, resume *time.Time) error {
	if !enabled && resume != nil {
		return errors.New("resume_requires_freeze")
	}
	if resume != nil && !resume.After(s.now()) {
		return errors.New("resume_must_be_future")
	}
	players, e := s.linkedTx(ctx, tx)
	if e != nil {
		return e
	}
	if _, ok := scheduled(players.Requests, id); ok {
		return errDeletionPending
	}
	var wasFrozen bool
	var previousResume sql.NullInt64
	if e := tx.QueryRowContext(ctx, "SELECT frozen,resume_at FROM accounts WHERE pvid=?", id).Scan(&wasFrozen, &previousResume); e != nil {
		return e
	}
	if e := s.Store.SetCredentials(ctx, tx, id, nil); e != nil {
		return e
	}
	var until any
	if resume != nil {
		until = resume.Unix()
	}
	_, e = tx.ExecContext(ctx, "UPDATE accounts SET frozen=?,resume_at=? WHERE pvid=?", enabled, until, id)
	if e != nil {
		return e
	}
	sameResume := (resume == nil && !previousResume.Valid) || (resume != nil && previousResume.Valid && resume.Unix() == previousResume.Int64)
	if enabled && (!wasFrozen || !sameResume) {
		return s.freezeNotice(ctx, tx, id, resume)
	}
	return nil
}

// Registry metadata is snapshotted before entering the account transaction.
// PV exports include owned records, including Disabled ones; no partner dispatch.
func (s *Service) Servers(ctx context.Context) (registry.State, error) {
	if s.Registry == nil {
		return registry.State{}, errors.New("registry_required")
	}
	return s.Registry.Repo.Read(ctx)
}
func (s *Service) DataRequest(ctx context.Context, tx *sql.Tx, st *State, actor, kind string, confirmed uint32, servers registry.State) (Request, error) {
	v, ok := st.Links[actor]
	if !ok {
		return Request{}, ErrNotLinked
	}
	return s.dataRequestIdentity(ctx, tx, st, actor, v, kind, confirmed, servers)
}

// Native guests have no Discord actor; share deletion semantics without creating
// a synthetic identity or granting ownership of unassigned registry records.
func (s *Service) dataRequestIdentity(ctx context.Context, tx *sql.Tx, st *State, actor string, v Identity, kind string, confirmed uint32, servers registry.State, transient ...bool) (Request, error) {
	snapshotOnly := len(transient) > 0 && transient[0]
	// Every delivered export must be authenticated; never create an unsigned fallback.
	if kind == "export" && s.ExportSigner == nil {
		return Request{}, errors.New("export_signing_unavailable")
	}
	if kind != "export" && kind != "deletion" {
		return Request{}, errors.New("invalid_request_kind")
	}
	if kind == "deletion" && confirmed != v.PVID {
		return Request{}, errors.New("confirmation_required")
	}
	if prior, ok := scheduled(st.Requests, v.PVID); ok {
		if kind == "deletion" {
			return prior, nil
		}
		return Request{}, errDeletionPending
	}
	r := Request{Owner: actor, PVID: v.PVID, Kind: kind, CreatedAt: s.now(), PVStatus: "completed", External: []External{}}
	var e error
	r.ID, e = token()
	if e != nil {
		return r, e
	}
	history, e := visits(ctx, tx, v.PVID)
	if e != nil {
		return r, e
	}
	var created int64
	var nickname, app string
	var frozen bool
	var resume sql.NullInt64
	if e = tx.QueryRowContext(ctx, "SELECT created_at,nickname,app_code,frozen,resume_at FROM accounts WHERE pvid=?", v.PVID).Scan(&created, &nickname, &app, &frozen, &resume); e != nil {
		return r, e
	}
	var coverage int64
	e = tx.QueryRowContext(ctx, "SELECT since FROM account_coverage WHERE pvid=?", v.PVID).Scan(&coverage)
	if e != nil && e != sql.ErrNoRows {
		return r, e
	}
	unknown := e == sql.ErrNoRows
	if kind == "export" {
		gameCodes := []string{}
		rows, err := tx.QueryContext(ctx, "SELECT app_code FROM account_games WHERE pvid=? ORDER BY app_code", v.PVID)
		if err != nil {
			return Request{}, err
		}
		for rows.Next() {
			var title string
			if err = rows.Scan(&title); err != nil {
				rows.Close()
				return Request{}, err
			}
			gameCodes = append(gameCodes, title)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return Request{}, err
		}
		photoData := ""
		if v.Photo != "" {
			raw, err := os.ReadFile(filepath.Join(s.PhotoDir, v.Photo))
			if err != nil {
				return r, err
			}
			photoData = base64.StdEncoding.EncodeToString(raw)
		}
		var resumeAt *time.Time
		if resume.Valid {
			at := time.Unix(resume.Int64, 0).UTC()
			resumeAt = &at
		}
		prior := []any{}
		for _, request := range st.Requests {
			if request.Owner == actor && request.PVID == v.PVID {
				prior = append(prior, cleanRequest(request))
			}
		}
		ownedServers := []registry.Server{}
		for _, server := range servers.Servers {
			if actor != "" && server.Owner == actor {
				copy := server
				copy.ContactHistory = append([]registry.ContactRecord(nil), server.ContactHistory...)
				ownedServers = append(ownedServers, copy)
			}
		}
		sort.Slice(ownedServers, func(i, j int) bool { return ownedServers[i].ID < ownedServers[j].ID })
		profileURL := s.profileURL(v)
		var preferences NotificationPreferences
		notices := []map[string]any{}
		if e = s.noticeTx(ctx, tx, func(ns *noticeState) error {
			preferences = ns.Preferences[actor]
			for _, n := range ns.Events {
				if n.Recipient == actor {
					notices = append(notices, map[string]any{"id": n.ID, "recipient_discord_id": n.Recipient, "pvid": n.PVID, "kind": n.Kind, "server_id": n.ServerID, "server_name": n.ServerName, "maintenance_starts_at": n.StartsAt, "resume_at": n.ResumeAt, "created_at": n.Created, "expires_at": n.Expires, "status": n.Status})
				}
			}
			return nil
		}); e != nil {
			return r, e
		}
		stats, err := s.statisticsTx(ctx, tx, st, v.PVID)
		if err != nil {
			return r, err
		}
		// Export assignment provenance alongside the chosen spelling. Zero time
		// denotes an unconfirmed placeholder, rather than a real confirmation.
		var nameKey, nameSource, approvalJSON string
		var nameAt int64
		var nameConfirmed bool
		if e = tx.QueryRowContext(ctx, `SELECT name_key,confirmed_at,source,approval_id,nickname_confirmed FROM nickname_claims JOIN accounts USING(pvid) WHERE pvid=?`, v.PVID).Scan(&nameKey, &nameAt, &nameSource, &approvalJSON, &nameConfirmed); e != nil {
			return r, e
		}
		var confirmedAt *time.Time
		if nameAt != 0 {
			at := time.Unix(nameAt, 0).UTC()
			confirmedAt = &at
		}
		var approval any
		if approvalJSON != "" {
			if e = json.Unmarshal([]byte(approvalJSON), &approval); e != nil {
				return r, e
			}
		}
		assignment := map[string]any{"normalized_key": nameKey, "confirmed_at": confirmedAt, "source": nameSource, "approval": approval}
		gamePreferences, err := pushoptions.Load(ctx, s.Store, tx, v.PVID)
		if err != nil {
			return r, err
		}
		letters, err := s.Mail.Export(ctx, tx, s.Store, v.PVID, app)
		if err != nil {
			return r, err
		}
		prefs, err := region.Load(ctx, tx, v.PVID, s.now())
		if err != nil {
			return r, err
		}
		social, err := socialExport(tx, v.PVID)
		if err != nil {
			return r, err
		}
		payload := map[string]any{
			"country_code": prefs.Country, "country_change_used": prefs.Changed,
			"supply_time":                   zoneView(v.PVID, prefs, s.now()),
			"social":                        social,
			"mail":                          letters,
			"scope":                         "platform-v",
			"game_data_included":            false,
			"nickname_confirmed":            nameConfirmed,
			"nickname_assignment":           assignment,
			"discord_discriminator":         v.DiscordDiscriminator,
			"profile_photo_revision":        v.PhotoRevision,
			"statistics":                    stats,
			"notification_preferences":      preferences,
			"preferred_world_id":            v.PreferredWorld,
			"game_notification_preferences": gamePreferences,
			"notifications":                 notices,
			"owned_servers":                 ownedServers,
			"display_name":                  displayName(v, nickname),
			"discord_display_name":          v.DiscordName,
			"display_name_override":         v.DisplayNameOverride,
			"frozen":                        frozen,
			"resume_at":                     resumeAt,
			"avatar_hash":                   v.AvatarHash,
			"prior_requests":                prior,
			"platform_role":                 servers.Roles[actor],
			"profile_photo_png_base64":      photoData,
			"pvid":                          v.PVID,
			"app_code":                      app, "game_codes": gameCodes,
			"nickname":                             nickname,
			"created_at":                           time.Unix(created, 0).UTC(),
			"discord_id":                           actor,
			"linked_at":                            v.LinkedAt,
			"profile_url":                          profileURL,
			"server_access":                        history,
			"account_login_history_since_creation": !unknown,
		}
		// Keep the existing export keys at 100px for earlier consumers.
		if v.Photo512 != "" {
			raw, err := os.ReadFile(filepath.Join(s.PhotoDir, v.Photo512))
			if err != nil {
				return r, err
			}
			payload["profile_url_512"] = s.photoURL(v.Photo512)
			payload["profile_photo_512_png_base64"] = base64.StdEncoding.EncodeToString(raw)
		}
		r.Export, e = json.Marshal(payload)
		if e != nil {
			return r, e
		}
		if !snapshotOnly {
			r.Collection, e = s.planExport(r.CreatedAt, history, unknown || coverage > created, servers)
			if e != nil {
				return r, e
			}
			r.PVStatus = "pending"
		} else {
			r.SignedExport, e = s.ExportSigner.Archive(s.PublicURL, r.ID, r.CreatedAt, s.now(), r.Export)
			if e != nil {
				return r, e
			}
		}
	} else {
		if s.DeletionGrace > 0 {
			if e = s.scheduleDeletion(ctx, tx, st, &r, frozen, resume); e != nil {
				return r, e
			}
		} else if e = s.erasePlayer(ctx, tx, st, &r, history, unknown || coverage > created, servers); e != nil {
			return r, e
		}
		for key, g := range st.Web {
			if g.PVID == v.PVID {
				delete(st.Web, key)
			}
		}
		for key, prior := range st.Requests {
			if prior.PVID == v.PVID && prior.Kind == "export" {
				prior.Collection = nil
				prior.Export = nil
				prior.SignedExport = nil
				prior.PVStatus = "deleted"
				st.Requests[key] = prior
			}
		}
		if err := browserDocument(ctx, s, tx, func(b *browserState) error {
			for key, v := range b.Sessions {
				if v.PVID == r.PVID {
					delete(b.Sessions, key)
				}
			}
			for key, v := range b.Exports {
				if v.PVID == r.PVID {
					delete(b.Exports, key)
				}
			}
			return nil
		}); err != nil {
			return r, err
		}
		for k, a := range st.Attempts {
			if a.LinkPVID == v.PVID {
				delete(st.Attempts, k)
			}
		}
	}
	// Keep account -> registry lock order. A registry failure aborts the
	// request. If the separate account commit fails, worlds stay disabled.
	if kind == "deletion" && actor != "" {
		if s.Registry == nil {
			return r, errors.New("registry_required")
		}
		if e = s.Registry.DisableOwner(ctx, actor); e != nil {
			return r, e
		}
	}
	if !snapshotOnly {
		stored := r
		if len(stored.SignedExport) != 0 {
			stored.Export = nil
		}
		st.Requests[r.ID] = stored
	}
	return r, nil
}

// Housekeeping bounds sensitive PV request/receipt retention.
func (s *Service) Cleanup(ctx context.Context) error {
	return s.change(ctx, func(st *State, tx *sql.Tx) error {
		now := s.now()
		if err := browserDocument(ctx, s, tx, func(_ *browserState) error { return nil }); err != nil {
			return err
		}
		ttl := s.Retention
		if ttl == 0 {
			ttl = 30 * 24 * time.Hour
		}
		for k, r := range st.Requests {
			if now.Sub(r.CreatedAt) > ttl && !(r.Kind == "deletion" && (r.PVStatus == "scheduled" || r.PVStatus == "pending")) {
				delete(st.Requests, k)
			}
		}
		for k, g := range st.Web {
			if !now.Before(g.Expires) {
				delete(st.Web, k)
			}
		}
		for k, a := range st.Attempts {
			if !now.Before(a.Expires) {
				delete(st.Attempts, k)
			}
		}
		for k, r := range st.Receipts {
			if now.Sub(r.At) > 7*24*time.Hour {
				delete(st.Receipts, k)
			}
		}
		return nil
	})
}

// The broker supplies one durable request ID. Repeated delivery after
// successful cleanup or retention expiry is harmless.
func (s *Service) completeDeletion(ctx context.Context, id string) error {
	matches := func(r Request) bool { return id != "" && r.ID == id && r.Kind == "deletion" && r.PVStatus == "pending" }
	var r Request
	if err := s.change(ctx, func(st *State, _ *sql.Tx) error {
		r = st.Requests[id]
		return nil
	}); err != nil {
		return err
	}
	if r.PVStatus == "scheduled" && r.Kind == "deletion" && r.ID == id && id != "" {
		if e := s.commitScheduled(ctx, id); e != nil {
			return e
		}
		if err := s.change(ctx, func(st *State, _ *sql.Tx) error { r = st.Requests[id]; return nil }); err != nil {
			return err
		}
	}
	if !matches(r) {
		return nil
	}
	if !r.RegistryDone {
		if s.Registry == nil {
			return errors.New("registry_required")
		}
		if e := s.Registry.EraseOwner(ctx, r.Owner); e != nil {
			return e
		}
		if e := s.change(ctx, func(st *State, _ *sql.Tx) error {
			v, ok := st.Requests[r.ID]
			if ok {
				v.RegistryDone = true
				st.Requests[r.ID] = v
			}
			return nil
		}); e != nil {
			return e
		}
	}
	if e := s.CleanPhotos(ctx); e != nil {
		return e
	}
	return s.change(ctx, func(st *State, _ *sql.Tx) error {
		current := st.Requests[id]
		if matches(current) && current.RegistryDone {
			current.PVStatus = "completed"
			st.Requests[id] = current
		}
		return nil
	})
}

func (s *Service) SNSList(ctx context.Context, id uint32) (map[string]string, error) {
	result := map[string]string{}
	e := s.change(ctx, func(st *State, _ *sql.Tx) error {
		for actor, v := range st.Links {
			if v.PVID == id {
				result["0"] = actor
				break
			}
		}
		return nil
	})
	return result, e
}

// Read only deletion metadata for administration and startup. Export
// payloads, credentials and profile records need no decoding or rewrite.
func (s *Service) pendingOwners(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	raw, err := s.Store.ReadDocument(ctx, tx, "players-v1")
	if err != nil || len(raw) == 0 {
		return nil, err
	}
	var doc struct {
		Requests map[string]struct {
			Owner  string
			Kind   string
			Status string `json:"pv_status"`
		}
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	owners := map[string]bool{}
	for _, r := range doc.Requests {
		if r.Owner != "" && r.Kind == "deletion" && (r.Status == "pending" || r.Status == "scheduled") {
			owners[r.Owner] = true
		}
	}
	return owners, nil
}

func (s *Service) OwnerAvailable(ctx context.Context, owner string) (bool, error) {
	var available bool
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		pending, err := s.pendingOwners(ctx, tx)
		available = !pending[owner]
		return err
	})
	return available && err == nil, err
}

// Migrate pre-upgrade requests before serving the first discovery request.
func (s *Service) DisablePendingWorlds(ctx context.Context) error {
	return s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		pending, err := s.pendingOwners(ctx, tx)
		if err != nil || len(pending) == 0 {
			return err
		}
		servers, err := s.Servers(ctx)
		if err != nil {
			return err
		}
		for _, v := range servers.Servers {
			if pending[v.Owner] && !v.Disabled {
				if err := s.Registry.DisableOwner(ctx, v.Owner); err != nil {
					return err
				}
				delete(pending, v.Owner)
			}
		}
		return nil
	})
}
