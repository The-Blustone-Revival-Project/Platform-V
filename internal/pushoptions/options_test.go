// SPDX-License-Identifier: GPL-3.0-only
package pushoptions

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/storage"
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestStrictPreferencePatches(t *testing.T) {
	for _, raw := range []string{`{}`, `[{"id":"hot_deal"}]`, `[{"id":"hot_deal","is_active":null}]`, `[{"id":"hot_deal","is_active":true}]`, `[{"id":"hot_deal","is_active":2}]`, `[{"id":"hot_deal","is_active":1.0}]`, `[{"id":"unknown","is_active":1}]`, `[{"id":"hot_deal","id":"msg_receive","is_active":1}]`, `[{"id":"hot_deal","is_active":1},{"id":"hot_deal","is_active":0}]`, `[null]`} {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Fatal("accepted invalid patch", raw)
		}
	}
	for _, raw := range []string{`null`, `[]`, `[{"id":"hot_deal","is_active":1}]`} {
		if _, err := Parse([]byte(raw)); err != nil {
			t.Fatal(raw, err)
		}
	}
}

func TestEncryptedPreferencePersistenceAndErasure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.db")
	key := bytes.Repeat([]byte{9}, 32)
	store, err := storage.Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if store != nil {
			store.Close()
		}
	})
	ctx := context.Background()
	now := time.Now().UTC()
	login, err := (accounts.Service{Repo: store}).Register(ctx, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := Native(ctx, store, "_SR", login.Account.PVID, login.OTP, []Option{{"hot_deal", 1}}, true, now)
	if err != nil || len(rows) != 10 {
		t.Fatal(rows, err)
	}
	err = store.Transaction(ctx, func(tx *sql.Tx) error {
		var blob []byte
		if err := tx.QueryRowContext(ctx, "SELECT value FROM game_notification_preferences WHERE pvid=?", login.Account.PVID).Scan(&blob); err != nil {
			return err
		}
		if bytes.Contains(blob, []byte("hot_deal")) {
			t.Fatal("stored plaintext preferences")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	store, err = storage.Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rows, err = Native(ctx, store, "_SR", login.Account.PVID, login.OTP, nil, false, now)
	if err != nil || rows[2].ID != "hot_deal" || rows[2].Active != 1 {
		t.Fatal(rows, err)
	}
	if _, err = Native(ctx, store, "_SR", login.Account.PVID, "wrong", []Option{{"hot_deal", 0}}, true, now); err == nil {
		t.Fatal("invalid OTP changed settings")
	}
	err = store.Transaction(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM accounts WHERE pvid=?", login.Account.PVID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	err = store.Transaction(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM game_notification_preferences WHERE pvid=?", login.Account.PVID).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			t.Fatal("erasure retained preferences")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
