// SPDX-License-Identifier: GPL-3.0-only
package pushoptions

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/storage"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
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
	ctx := accounts.WithServerSelection(context.Background(), 4)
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

func TestWorldBoundOTPAndLegacyDefaults(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "test.db"), bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	a := accounts.Service{Repo: store}
	ctx := context.Background()
	guest, err := a.Register(ctx, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	id := guest.Account.PVID
	call := func(otp string, patch []Option) ([]Option, error) {
		return Native(ctx, store, "_SR", id, otp, patch, patch != nil, time.Now())
	}
	if _, err = call(guest.OTP, []Option{{"hot_deal", 1}}); err != accounts.ErrCredentials {
		t.Fatal("unbound", err)
	}
	legacy := defaults()
	legacy[2].Active = 1
	raw, _ := json.Marshal(legacy)
	if err = store.Transaction(ctx, func(tx *sql.Tx) error { return store.WriteGamePreferencesTx(ctx, tx, id, raw) }); err != nil {
		t.Fatal(err)
	}
	login := func(world int32) string {
		v, e := a.Authenticate(accounts.WithServerSelection(ctx, world), "_SR", id, guest.VSToken)
		if e != nil {
			t.Fatal(e)
		}
		return v.OTP
	}
	first := login(4)
	if rows, e := call(first, []Option{{"do_not_disturb", 1}}); e != nil || rows[0].Active != 1 || rows[2].Active != 1 {
		t.Fatal(rows, e)
	}
	second := login(9)
	if _, e := call(first, []Option{{"hot_deal", 0}}); e != accounts.ErrCredentials {
		t.Fatal("stale OTP", e)
	}
	if rows, e := call(second, nil); e != nil || rows[0].Active != 0 || rows[2].Active != 1 {
		t.Fatal(rows, e)
	}
	if rows, e := call(second, []Option{{"hot_deal", 0}}); e != nil || rows[2].Active != 0 {
		t.Fatal(rows, e)
	}
	if rows, e := call(login(4), nil); e != nil || rows[0].Active != 1 || rows[2].Active != 1 {
		t.Fatal(rows, e)
	}
}
