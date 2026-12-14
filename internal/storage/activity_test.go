// SPDX-License-Identifier: GPL-3.0-only
package storage

import (
	"blustone-platformv/internal/accounts"
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestActivityConcurrentDayCountingPersists(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "activity.db")
	key := bytes.Repeat([]byte{8}, 32)
	s, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	svc := accounts.Service{Repo: s, Now: func() time.Time { return now }}
	guest, err := svc.Register(ctx, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(24 * time.Hour)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.Authenticate(ctx, "_SR", guest.Account.PVID, guest.VSToken); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Transaction(ctx, func(tx *sql.Tx) error {
		a, err := ReadActivityTx(ctx, tx, guest.Account.PVID)
		if err != nil {
			return err
		}
		if a.Days != 2 || a.PreviousLogin == nil || !a.PreviousLogin.Equal(guest.Account.CreatedAt) || a.LastLogin == nil || !a.LastLogin.Equal(now) {
			t.Fatalf("unexpected persisted activity: %+v", a)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
