// SPDX-License-Identifier: GPL-3.0-only
package storage

import (
	"blustone-platformv/internal/accounts"
	"context"
	"database/sql"
	"time"
)

// Additive migrations preserve existing identities and mark their historical
// server coverage unknown. Fresh accounts begin coverage at creation.
func (s *SQLite) ensurePlayerSchema() error {
	rows, e := s.db.Query("PRAGMA table_info(accounts)")
	if e != nil {
		return e
	}
	columns := map[string]bool{}
	for rows.Next() {
		var id, nn, pk int
		var name, kind string
		var def any
		if e = rows.Scan(&id, &name, &kind, &nn, &def, &pk); e != nil {
			rows.Close()
			return e
		}
		columns[name] = true
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, c := range []struct{ name, kind string }{{"credential_epoch", "INTEGER NOT NULL DEFAULT 0"}, {"frozen", "INTEGER NOT NULL DEFAULT 0"}, {"resume_at", "INTEGER"}, {"otp_server_id", "INTEGER NOT NULL DEFAULT 0"}} {
		if !columns[c.name] {
			if _, e = s.db.Exec("ALTER TABLE accounts ADD COLUMN " + c.name + " " + c.kind); e != nil {
				return e
			}
		}
	}
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS game_notification_preferences(pvid INTEGER PRIMARY KEY REFERENCES accounts(pvid) ON DELETE CASCADE,value BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS player_documents(name TEXT PRIMARY KEY,value BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS chat_stats(pvid INTEGER REFERENCES accounts(pvid) ON DELETE CASCADE,server_id INTEGER,social INTEGER,guild INTEGER,days INTEGER,best INTEGER,PRIMARY KEY(pvid,server_id))`,
		`CREATE TABLE IF NOT EXISTS world_records(pvid INTEGER NOT NULL,server_id INTEGER NOT NULL,revision INTEGER NOT NULL,name TEXT NOT NULL,body BLOB NOT NULL,PRIMARY KEY(pvid,server_id))`,
		`CREATE INDEX IF NOT EXISTS records_by_world ON world_records(server_id,pvid)`,
		`CREATE TABLE IF NOT EXISTS world_leaders(server_id INTEGER NOT NULL,day TEXT NOT NULL,metric TEXT NOT NULL,place INTEGER NOT NULL,pvid INTEGER NOT NULL,PRIMARY KEY(server_id,day,metric,pvid),FOREIGN KEY(pvid,server_id) REFERENCES world_records(pvid,server_id) ON DELETE CASCADE)`,
		`CREATE INDEX IF NOT EXISTS leaders_by_player ON world_leaders(pvid,server_id)`,
		`CREATE TABLE IF NOT EXISTS ranking_days(server_id INTEGER PRIMARY KEY,day TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS world_rankings(pvid INTEGER NOT NULL,server_id INTEGER NOT NULL,day TEXT NOT NULL,badges BLOB NOT NULL,PRIMARY KEY(server_id,day,pvid),FOREIGN KEY(pvid,server_id) REFERENCES world_records(pvid,server_id) ON DELETE CASCADE)`,
		`CREATE INDEX IF NOT EXISTS rankings_by_player ON world_rankings(pvid,server_id)`,
		`CREATE TABLE IF NOT EXISTS account_visits(pvid INTEGER NOT NULL,server_id INTEGER NOT NULL,first_at INTEGER NOT NULL,last_at INTEGER NOT NULL,PRIMARY KEY(pvid,server_id))`,
		`CREATE TABLE IF NOT EXISTS account_activity(pvid INTEGER PRIMARY KEY REFERENCES accounts(pvid) ON DELETE CASCADE,tracking_since INTEGER NOT NULL,days INTEGER NOT NULL,last_day TEXT NOT NULL,last_login INTEGER NOT NULL,previous_login INTEGER)`,
		`CREATE TABLE IF NOT EXISTS account_coverage(pvid INTEGER PRIMARY KEY,since INTEGER NOT NULL)`} {
		if _, e = s.db.Exec(q); e != nil {
			return e
		}
	}
	// Older published standings have no net amount until the next daily refresh.
	var hasAmount bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('world_leaders') WHERE name='net_amount')").Scan(&hasAmount); err != nil {
		return err
	}
	if !hasAmount {
		if _, err := s.db.Exec("ALTER TABLE world_leaders ADD COLUMN net_amount INTEGER"); err != nil {
			return err
		}
	}
	return s.ensureSocialSchema()
}
func recordVisit(ctx context.Context, tx *sql.Tx, id uint32, at time.Time) error {
	// Called only on OTP issuance, in the transaction that installs that OTP.
	server := accounts.SelectedServer(ctx)

	if server <= 0 {
		return nil
	}
	_, e := tx.ExecContext(ctx, `INSERT INTO account_visits VALUES(?,?,?,?) ON CONFLICT(pvid,server_id) DO UPDATE SET last_at=excluded.last_at`, id, server, at.Unix(), at.Unix())
	if e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, `INSERT OR IGNORE INTO world_mail_logins(job,pvid)
 SELECT j.id,? FROM world_mail_jobs j WHERE j.world=? AND j.ends>0 AND j.ends>? AND j.starts<=? AND j.body IS NOT NULL
 AND EXISTS(SELECT 1 FROM accounts WHERE pvid=? AND account_kind='player')`, id, server, at.Unix(), at.Unix(), id)
	return e
}

// Transaction is shared by lifecycle changes and the encrypted player document,
// so revocation/deletion cannot commit independently of their request receipt.
func (s *SQLite) Transaction(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = fn(tx); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *SQLite) ReadDocument(ctx context.Context, tx *sql.Tx, name string) ([]byte, error) {
	var b []byte
	e := tx.QueryRowContext(ctx, "SELECT value FROM player_documents WHERE name=?", name).Scan(&b)
	if e == sql.ErrNoRows {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	return s.open(b, []byte("player:"+name))
}
func (s *SQLite) WriteDocument(ctx context.Context, tx *sql.Tx, name string, b []byte) error {
	blob, e := s.seal(b, []byte("player:"+name))
	if e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, "INSERT INTO player_documents VALUES(?,?) ON CONFLICT(name) DO UPDATE SET value=excluded.value", name, blob)
	return e
}

// SetCredentials invalidates the old OTP even when the account remains frozen.
// The verifier is updated only for explicit revocation or Discord credential issue.
func (s *SQLite) SetCredentials(ctx context.Context, tx *sql.Tx, id uint32, hash []byte) error {
	if _, e := tx.ExecContext(ctx, "DELETE FROM game_sessions WHERE pvid=?", id); e != nil {
		return e
	}
	// A freeze keeps the login verifier. Explicit sign-out supplies a fresh
	// verifier. The epoch protects in-flight logins and web capabilities.
	var epoch int64
	return tx.QueryRowContext(ctx, "UPDATE accounts SET vs_hash=coalesce(?,vs_hash),credential_epoch=credential_epoch+1 WHERE pvid=? RETURNING credential_epoch", hash, id).Scan(&epoch)
}

// Verify and issue a linking capability under one SQLite transaction; checking
// OTP before opening the transaction could race a login, freeze or revocation.
func (s *SQLite) VerifyOTPTx(ctx context.Context, tx *sql.Tx, app string, id uint32, otp string, now time.Time) (int64, error) {
	return s.ValidateGameTx(ctx, tx, app, id, 0, otp, "", now)
}
