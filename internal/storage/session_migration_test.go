// SPDX-License-Identifier: GPL-3.0-only
package storage

import (
	"blustone-platformv/internal/accounts"
	"bytes"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestUpgradeKeepsLiveOTPButRequiresLoginForAlias(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pv.db")
	key := bytes.Repeat([]byte{9}, 32)
	ctx := accounts.WithServerSelection(t.Context(), 4)
	s, e := Open(path, key)
	if e != nil {
		t.Fatal(e)
	}
	a, e := (accounts.Service{Repo: s}).Register(ctx, "_SR")
	if e != nil {
		t.Fatal(e)
	}
	id := a.Account.PVID
	// Recreate the prior schema with a live encrypted, world-scoped OTP.
	for _, q := range []string{
		"UPDATE accounts SET (otp_cipher,otp_expires_at,otp_server_id)=(SELECT otp_cipher,otp_expires_at,world_id FROM game_sessions)",
		"DROP TRIGGER account_initial_game", "DROP TABLE account_games", "DROP TABLE game_sessions",
	} {
		if _, e = s.db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	s.Close()
	for pass := 0; pass < 2; pass++ {
		s, e = Open(path, key)
		if e != nil {
			t.Fatal(e)
		}
		e = s.Transaction(ctx, func(tx *sql.Tx) error {
			if _, e := s.ValidateGameTx(ctx, tx, "_SR", id, 4, a.OTP, "", time.Now()); e != nil {
				return e
			}
			var unbound bool
			if e := tx.QueryRow("SELECT binding_hash IS NULL AND family_hash IS NULL AND length(a.otp_cipher)=0 AND login_generation=1 FROM game_sessions g JOIN accounts a USING(pvid)").Scan(&unbound); e != nil {
				return e
			}
			if !unbound {
				t.Fatal("unexpected migrated proof")
			}
			return nil
		})
		if e != nil {
			t.Fatal(e)
		}
		s.Close()
	}
}

func TestSessionErasureCascades(t *testing.T) {
	s, e := Open(filepath.Join(t.TempDir(), "test.db"), bytes.Repeat([]byte{8}, 32))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	a, e := (accounts.Service{Repo: s}).Register(t.Context(), "_SR")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("DELETE FROM accounts WHERE pvid=?", a.Account.PVID); e != nil {
		t.Fatal(e)
	}
	var count int
	if e = s.db.QueryRow("SELECT (SELECT count(*) FROM account_games)+(SELECT count(*) FROM game_sessions)").Scan(&count); e != nil || count != 0 {
		t.Fatal("session survived erasure", e)
	}
}
