// SPDX-License-Identifier: GPL-3.0-only
package storage

import (
	"blustone-platformv/internal/nicknames"
	"context"
	"database/sql"
	"errors"
	"time"
)

// Existing account spellings are reserved atomically but remain unconfirmed.
// A legacy normalized collision stops migration instead of silently renaming users.
func (s *SQLite) ensureNicknameSchema() error {
	return s.Transaction(context.Background(), func(tx *sql.Tx) error {
		rows, e := tx.Query("PRAGMA table_info(accounts)")
		if e != nil {
			return e
		}
		found := false
		for rows.Next() {
			var id, nn, pk int
			var name, kind string
			var def any
			if e = rows.Scan(&id, &name, &kind, &nn, &def, &pk); e != nil {
				rows.Close()
				return e
			}
			if name == "nickname_confirmed" {
				found = true
			}
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		if !found {
			if _, e = tx.Exec("ALTER TABLE accounts ADD COLUMN nickname_confirmed INTEGER NOT NULL DEFAULT 0"); e != nil {
				return e
			}
		}
		if _, e = tx.Exec(`CREATE TABLE IF NOT EXISTS nickname_claims(pvid INTEGER PRIMARY KEY REFERENCES accounts(pvid) ON DELETE CASCADE,name_key TEXT NOT NULL UNIQUE,confirmed_at INTEGER NOT NULL,source TEXT NOT NULL,approval_id TEXT NOT NULL DEFAULT '')`); e != nil {
			return e
		}
		rows, e = tx.Query("SELECT pvid,nickname FROM accounts WHERE pvid NOT IN(SELECT pvid FROM nickname_claims)")
		if e != nil {
			return e
		}
		type item struct {
			id   uint32
			name string
		}
		var missing []item
		for rows.Next() {
			var v item
			if e = rows.Scan(&v.id, &v.name); e != nil {
				rows.Close()
				return e
			}
			missing = append(missing, v)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		for _, v := range missing {
			if e = s.RegisterNicknameTx(context.Background(), tx, v.id, v.name); e != nil {
				return errors.New("legacy nickname collision; resolve existing account names before migration")
			}
		}
		return nil
	})
}

func (s *SQLite) RegisterNicknameTx(ctx context.Context, tx *sql.Tx, id uint32, name string) error {
	_, e := tx.ExecContext(ctx, "INSERT INTO nickname_claims(pvid,name_key,confirmed_at,source) VALUES(?,?,0,'placeholder')", id, nicknames.Key(name))
	return e
}

func (s *SQLite) NicknameConfirmed(ctx context.Context, id uint32) (bool, error) {
	var exists bool
	e := s.db.QueryRowContext(ctx, "SELECT nickname_confirmed FROM accounts WHERE pvid=?", id).Scan(&exists)
	return exists, e
}

// AssignNicknameTx shares the credential/actor verification transaction. SQLite's
// UNIQUE index is the final authority, even across multiple service processes.
func (s *SQLite) AssignNicknameTx(ctx context.Context, tx *sql.Tx, id uint32, name string, initial bool, source, approval string, at time.Time) error {
	var old string
	var confirmed bool
	e := tx.QueryRowContext(ctx, "SELECT name_key,nickname_confirmed FROM nickname_claims JOIN accounts USING(pvid) WHERE pvid=?", id).Scan(&old, &confirmed)
	if e != nil {
		return e
	}
	if initial && e == nil && confirmed {
		if old == nicknames.Key(name) {
			return nil
		}
		return nicknames.ErrConfirmed
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO nickname_claims(pvid,name_key,confirmed_at,source,approval_id) VALUES(?,?,?,?,?) ON CONFLICT(pvid) DO UPDATE SET name_key=excluded.name_key,source=excluded.source,approval_id=excluded.approval_id,confirmed_at=excluded.confirmed_at`, id, nicknames.Key(name), at.Unix(), source, approval)
	if constraint(e) {
		return nicknames.ErrTaken
	}
	if e != nil {
		return e
	}
	result, e := tx.ExecContext(ctx, "UPDATE accounts SET nickname=?,nickname_confirmed=1 WHERE pvid=?", name, id)
	if e != nil {
		return e
	}
	n, e := result.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *SQLite) ConfirmNickname(ctx context.Context, app string, id uint32, otp, name string, p *nicknames.Policy, at time.Time) (string, error) {
	var result string
	e := s.Transaction(ctx, func(tx *sql.Tx) error {
		if _, e := s.VerifyOTPTx(ctx, tx, app, id, otp, at); e != nil {
			return e
		}
		var existing, key string
		var confirmed bool
		if e := tx.QueryRowContext(ctx, "SELECT nickname,name_key,nickname_confirmed FROM accounts JOIN nickname_claims USING(pvid) WHERE pvid=?", id).Scan(&existing, &key, &confirmed); e != nil {
			return e
		}
		if confirmed {
			// A retry can only return the stored spelling, including a grandfathered name.
			if key == nicknames.Key(name) {
				result = existing
				return nil
			}
			return nicknames.ErrConfirmed
		}
		clean, e := p.Check(name, false)
		if e != nil {
			return e
		}
		if e = s.AssignNicknameTx(ctx, tx, id, clean, true, "native", "", at); e != nil {
			return e
		}
		return tx.QueryRowContext(ctx, "SELECT nickname FROM accounts WHERE pvid=?", id).Scan(&result)
	})
	return result, e
}
