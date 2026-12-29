// SPDX-License-Identifier: GPL-3.0-only
package storage

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/nicknames"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestNicknameMigrationCollisionDoesNotRename(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	key := bytes.Repeat([]byte{9}, 32)
	s, e := Open(path, key)
	if e != nil {
		t.Fatal(e)
	}
	svc := accounts.Service{Repo: s}
	a, _ := svc.Register(ctx, "_SR")
	b, _ := svc.Register(ctx, "_SR")
	// Simulate a pre-feature store whose two names normalize to the same value.
	if _, e = s.db.Exec("DROP TABLE nickname_claims"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("UPDATE accounts SET nickname='Café' WHERE pvid=?", a.Account.PVID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("UPDATE accounts SET nickname='CAFÉ' WHERE pvid=?", b.Account.PVID); e != nil {
		t.Fatal(e)
	}
	if e = s.ensureNicknameSchema(); e == nil {
		t.Fatal("collision migration succeeded")
	}
	var got string
	if e = s.db.QueryRow("SELECT nickname FROM accounts WHERE pvid=?", a.Account.PVID).Scan(&got); e != nil || got != "Café" {
		t.Fatal(got, e)
	}
	if _, e = s.db.Exec("UPDATE accounts SET nickname='Other' WHERE pvid=?", b.Account.PVID); e != nil {
		t.Fatal(e)
	}
	if e = s.ensureNicknameSchema(); e != nil {
		t.Fatal(e)
	}
	named, e := s.NicknameConfirmed(ctx, a.Account.PVID)
	if e != nil || named {
		t.Fatal(named, e)
	}
	if _, e = s.ConfirmNickname(ctx, "_SR", b.Account.PVID, b.OTP, "CAFÉ", nicknames.New(nil, nil), time.Now()); !errors.Is(e, nicknames.ErrTaken) {
		t.Fatal(e)
	}
	s.Close()
}

func TestAtomicNicknameClaimsAndOTP(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "accounts.db")
	key := bytes.Repeat([]byte{4}, 32)
	s, e := Open(path, key)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	a := accounts.Service{Repo: s}
	one, _ := a.Register(ctx, "_SR")
	two, _ := a.Register(ctx, "_SR")
	p := nicknames.New(nil, nil)
	if _, e = s.ConfirmNickname(ctx, "_SR", one.Account.PVID, "wrong", "Café", p, time.Now()); !errors.Is(e, accounts.ErrCredentials) {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i, l := range []accounts.Login{one, two} {
		wg.Add(1)
		go func(i int, l accounts.Login) {
			defer wg.Done()
			name := []string{"Café", "CAFE\u0301"}[i]
			_, e := s.ConfirmNickname(ctx, "_SR", l.Account.PVID, l.OTP, name, p, time.Now())
			results <- e
		}(i, l)
	}
	wg.Wait()
	close(results)
	success, taken := 0, 0
	for e := range results {
		if e == nil {
			success++
		} else if errors.Is(e, nicknames.ErrTaken) {
			taken++
		} else {
			t.Fatal(e)
		}
	}
	if success != 1 || taken != 1 {
		t.Fatal(success, taken)
	}
	// Persistence and native retry return the committed spelling, not a new casing.
	var owner uint32
	var spelling string
	if e = s.db.QueryRow("SELECT pvid,nickname FROM accounts WHERE nickname_confirmed=1").Scan(&owner, &spelling); e != nil {
		t.Fatal(e)
	}
	otp := one.OTP
	if owner == two.Account.PVID {
		otp = two.OTP
	}
	got, e := s.ConfirmNickname(ctx, "_SR", owner, otp, "CAFÉ", p, time.Now())
	if e != nil || got != spelling {
		t.Fatal(got, e)
	}
	if _, e = s.ConfirmNickname(ctx, "_SR", owner, otp, "Different", p, time.Now()); !errors.Is(e, nicknames.ErrConfirmed) {
		t.Fatal(e)
	}
	s.Close()
	s, e = Open(path, key)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	named, e := s.NicknameConfirmed(ctx, owner)
	if e != nil || !named {
		t.Fatal(named, e)
	}
}

func TestExistingNicknameRetry(t *testing.T) {
	ctx := context.Background()
	s, e := Open(filepath.Join(t.TempDir(), "legacy.db"), bytes.Repeat([]byte{4}, 32))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	svc := accounts.Service{Repo: s}
	for _, old := range []string{"Z", "Old Name", "LongerThanTwelve", "[DEV] Nick Stinger", "［Old］", "F]ox"} {
		a, e := svc.Register(ctx, "_SR")
		if e != nil {
			t.Fatal(e)
		}
		id := a.Account.PVID
		e = s.Transaction(ctx, func(tx *sql.Tx) error { return s.AssignNicknameTx(ctx, tx, id, old, true, "native", "", time.Now()) })
		if e != nil {
			t.Fatal(e)
		}
		got, e := s.ConfirmNickname(ctx, "_SR", id, a.OTP, old, nicknames.New(nil, nil), time.Now())
		if e != nil || got != old {
			t.Fatal(got, e)
		}
	}
}
