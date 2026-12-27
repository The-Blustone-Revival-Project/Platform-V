// SPDX-License-Identifier: GPL-3.0-only
package storage

import (
	"blustone-platformv/internal/accounts"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestGuestCredentialsPersistWithoutDeviceRestoration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "accounts.db")
	key := bytes.Repeat([]byte{7}, 32)
	s, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	svc := accounts.Service{Repo: s}
	first, err := svc.Register(ctx, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.Register(ctx, "_SR")
	if err != nil || first.Account.PVID == second.Account.PVID {
		t.Fatal("registration restored an identity", err)
	}
	for _, token := range []string{first.VSToken, first.OTP} {
		raw, e := base64.StdEncoding.DecodeString(token)
		if e != nil || len(token) != 44 || len(raw) != 32 {
			t.Fatal("wrong token representation")
		}
	}
	if first.VSToken == first.OTP {
		t.Fatal("credential purposes share a secret")
	}
	if err = svc.ValidateOTP(ctx, "_SR", first.Account.PVID, first.OTP); err != nil {
		t.Fatal(err)
	}
	if err = svc.ValidateOTP(ctx, "_SR", first.Account.PVID, second.OTP); !errors.Is(err, accounts.ErrCredentials) {
		t.Fatal("wrong account OTP accepted")
	}
	for _, file := range []string{path, path + "-wal"} {
		data, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		if bytes.Contains(data, []byte(first.VSToken)) || bytes.Contains(data, []byte(first.OTP)) {
			t.Fatal("plaintext credential on disk")
		}
	}
	s.Close()
	s, err = Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	svc.Repo = s
	if err = svc.ValidateOTP(ctx, "_SR", first.Account.PVID, first.OTP); err != nil {
		t.Fatal("restart lost active OTP", err)
	}
	login, err := svc.Authenticate(ctx, "_SR", first.Account.PVID, first.VSToken)
	if err != nil || login.OTP == first.OTP || login.VSToken != first.VSToken {
		t.Fatal("login did not rotate OTP/preserve login credential", err)
	}
	if _, err = svc.Authenticate(ctx, "_SR", first.Account.PVID, second.VSToken); !errors.Is(err, accounts.ErrCredentials) {
		t.Fatal("wrong credential accepted")
	}
	if _, err = svc.Authenticate(ctx, "other-app", first.Account.PVID, first.VSToken); !errors.Is(err, accounts.ErrCredentials) {
		t.Fatal("app isolation failed")
	}
	bad, e := Open(path, bytes.Repeat([]byte{8}, 32))
	if e == nil {
		bad.Close()
		t.Fatal("wrong master key accepted")
	}
}

func TestOTPRotationExpiryAndConfiguredLifetime(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "accounts.db"), bytes.Repeat([]byte{11}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	svc := accounts.Service{Repo: s, Now: func() time.Time { return now }}
	a, err := svc.Register(ctx, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Lookup(ctx, a.Account.PVID)
	if err != nil || !r.OTPExpiresAt.Equal(now.Add(30*24*time.Hour)) {
		t.Fatal("default expiry", err)
	}
	if _, err = svc.Authenticate(ctx, "_SR", a.Account.PVID, "wrong"); !errors.Is(err, accounts.ErrCredentials) {
		t.Fatal("bad login accepted")
	}
	if err = svc.ValidateOTP(ctx, "_SR", a.Account.PVID, a.OTP); err != nil {
		t.Fatal("failed login invalidated OTP")
	}
	now = r.OTPExpiresAt.Add(-time.Second)
	if err = svc.ValidateOTP(ctx, "_SR", a.Account.PVID, a.OTP); err != nil {
		t.Fatal("expired early")
	}
	now = r.OTPExpiresAt
	if err = svc.ValidateOTP(ctx, "_SR", a.Account.PVID, a.OTP); !errors.Is(err, accounts.ErrCredentials) {
		t.Fatal("expired OTP accepted")
	}
	svc.OTPTTL = 48 * time.Hour
	b, err := svc.Authenticate(ctx, "_SR", a.Account.PVID, a.VSToken)
	if err != nil {
		t.Fatal("expired OTP prevented account login", err)
	}
	if b.OTP == a.OTP || b.VSToken != a.VSToken {
		t.Fatal("wrong rotation")
	}
	if err = svc.ValidateOTP(ctx, "_SR", a.Account.PVID, a.OTP); !errors.Is(err, accounts.ErrCredentials) {
		t.Fatal("old OTP accepted")
	}
	r, err = s.Lookup(ctx, a.Account.PVID)
	if err != nil || !r.OTPExpiresAt.Equal(now.Add(48*time.Hour)) {
		t.Fatal("configured expiry", err)
	}
	svc.OTPTTL = time.Hour // configuration changes do not rewrite existing expiry.
	now = now.Add(47 * time.Hour)
	if err = svc.ValidateOTP(ctx, "_SR", a.Account.PVID, b.OTP); err != nil {
		t.Fatal("configuration retroactively expired token")
	}
	if _, err = s.db.Exec("UPDATE game_sessions SET otp_expires_at=otp_expires_at+1 WHERE pvid=?", int64(a.Account.PVID)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Lookup(ctx, a.Account.PVID); err == nil {
		t.Fatal("expiry tampering accepted")
	}
}

func TestLegacyStoreMigrationRequiresOTPRefresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.db")
	key := bytes.Repeat([]byte{12}, 32)
	s, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	svc := accounts.Service{Repo: s}
	a, err := svc.Register(ctx, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	// Recreate the original pre-expiry ciphertext and schema, then reopen.
	blob, err := s.seal([]byte(a.OTP), aad(a.Account))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE accounts SET otp_cipher=? WHERE pvid=?", blob, int64(a.Account.PVID)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("DROP TABLE game_sessions"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("ALTER TABLE accounts DROP COLUMN otp_expires_at"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	svc.Repo = s
	if err = svc.ValidateOTP(ctx, "_SR", a.Account.PVID, a.OTP); !errors.Is(err, accounts.ErrCredentials) {
		t.Fatal("legacy OTP accepted")
	}
	b, err := svc.Authenticate(ctx, "_SR", a.Account.PVID, a.VSToken)
	if err != nil {
		t.Fatal(err)
	}
	if b.OTP == a.OTP {
		t.Fatal("legacy OTP not replaced")
	}
	if err = svc.ValidateOTP(ctx, "_SR", a.Account.PVID, b.OTP); err != nil {
		t.Fatal("new OTP rejected", err)
	}
}

func TestConcurrentLoginsLeaveOneActiveOTP(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "accounts.db"), bytes.Repeat([]byte{13}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	svc := accounts.Service{Repo: s}
	a, err := svc.Register(ctx, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	tokens := make(chan string, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, e := svc.Authenticate(ctx, "_SR", a.Account.PVID, a.VSToken)
			if e != nil {
				t.Error(e)
				return
			}
			tokens <- b.OTP
		}()
	}
	wg.Wait()
	close(tokens)
	active, total := 0, 0
	for token := range tokens {
		total++
		e := svc.ValidateOTP(ctx, "_SR", a.Account.PVID, token)
		if e == nil {
			active++
		} else if !errors.Is(e, accounts.ErrCredentials) {
			t.Fatal(e)
		}
	}
	if total != 16 || active != 1 {
		t.Fatalf("logins=%d, active OTPs=%d", total, active)
	}
	if err = svc.ValidateOTP(ctx, "_SR", a.Account.PVID, a.OTP); !errors.Is(err, accounts.ErrCredentials) {
		t.Fatal("registration OTP survived new logins")
	}
}

func TestAtomicIDReservationAndConcurrentGuestCreation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "accounts.db"), bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	svc := accounts.Service{Repo: s}
	var wg sync.WaitGroup
	ids := make(chan uint32, 32)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a, e := svc.Register(ctx, "_SR")
			if e != nil {
				t.Error(e)
				return
			}
			ids <- a.Account.PVID
		}()
	}
	wg.Wait()
	close(ids)
	seen := map[uint32]bool{}
	for id := range ids {
		if id == 0 || seen[id] {
			t.Fatal("bad identity reservation")
		}
		seen[id] = true
	}
	if len(seen) != 32 {
		t.Fatal("lost registrations")
	}
	var id uint32
	for id = range seen {
		break
	}
	record, e := s.Lookup(ctx, id)
	if e != nil {
		t.Fatal(e)
	}
	if _, err = s.db.Exec("DELETE FROM accounts WHERE pvid=?", int64(id)); err != nil {
		t.Fatal(err)
	}
	if err = s.Insert(ctx, record); !errors.Is(err, accounts.ErrConflict) {
		t.Fatal("deleted identity reused")
	}
}

func TestSyntheticRosterMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.db")
	key := bytes.Repeat([]byte{7}, 32)
	s, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	// Recreate the previous schema, including two frozen accounts.
	_, err = s.db.Exec(`DROP VIEW player_directory;
 ALTER TABLE accounts DROP COLUMN account_kind;
 ALTER TABLE accounts DROP COLUMN operator_note;
 INSERT INTO reserved_pvids VALUES(1),(2);
 INSERT INTO accounts(pvid,app_code,nickname,created_at,vs_hash,otp_cipher,frozen)
 VALUES(1,'_SR','[NPC]Human',1,randomblob(32),X'',1),(2,'_SR','Bot',1,randomblob(32),X'',1);
 INSERT INTO nickname_claims(pvid,name_key,confirmed_at,source)
 VALUES(1,'human',1,'player'),(2,'bot',1,'fixture-world-npc-v1')`)
	s.Close()
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		s, err = Open(path, key)
		if err != nil {
			t.Fatal(err)
		}
		var visible, synthetic int
		if err = s.db.QueryRow(`SELECT (SELECT count(*) FROM player_directory WHERE pvid=1 AND (SELECT operator_note FROM accounts WHERE pvid=1)=''),
 (SELECT count(*) FROM accounts WHERE pvid=2 AND account_kind='synthetic' AND frozen=1)`).Scan(&visible, &synthetic); err != nil || visible != 1 || synthetic != 1 {
			t.Fatal(visible, synthetic, err)
		}
		var note string
		if err = s.db.QueryRow("SELECT operator_note FROM accounts WHERE pvid=2").Scan(&note); err != nil || note != []string{"This NPC was made for the fixture server.", "Edited"}[i] {
			t.Fatal(note, err)
		}
		if _, err = s.db.Exec("UPDATE accounts SET operator_note='Edited' WHERE pvid=2; UPDATE nickname_claims SET source='player'"); err != nil {
			t.Fatal(err)
		}
		s.Close()
	}
}
