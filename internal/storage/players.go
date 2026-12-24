// SPDX-License-Identifier: GPL-3.0-only
package storage

import (
	"blustone-platformv/internal/accounts"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"strconv"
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
		`CREATE TABLE IF NOT EXISTS account_visits(pvid INTEGER NOT NULL,server_id INTEGER NOT NULL,first_at INTEGER NOT NULL,last_at INTEGER NOT NULL,PRIMARY KEY(pvid,server_id))`,
		`CREATE TABLE IF NOT EXISTS account_activity(pvid INTEGER PRIMARY KEY REFERENCES accounts(pvid) ON DELETE CASCADE,tracking_since INTEGER NOT NULL,days INTEGER NOT NULL,last_day TEXT NOT NULL,last_login INTEGER NOT NULL,previous_login INTEGER)`,
		`CREATE TABLE IF NOT EXISTS account_coverage(pvid INTEGER PRIMARY KEY,since INTEGER NOT NULL)`} {
		if _, e = s.db.Exec(q); e != nil {
			return e
		}
	}
	return s.ensureSocialSchema()
}
func recordVisit(ctx context.Context, tx *sql.Tx, id uint32, at time.Time) error {
	// Called only on OTP issuance, in the transaction that installs that OTP.
	server := accounts.SelectedServer(ctx)
	if _, err := tx.ExecContext(ctx, "UPDATE accounts SET otp_server_id=? WHERE pvid=?", server, id); err != nil {
		return err
	}
	if server <= 0 {
		return nil
	}
	_, e := tx.ExecContext(ctx, `INSERT INTO account_visits VALUES(?,?,?,?) ON CONFLICT(pvid,server_id) DO UPDATE SET last_at=excluded.last_at`, id, server, at.Unix(), at.Unix())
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
	var app string
	if e := tx.QueryRowContext(ctx, "SELECT app_code FROM accounts WHERE pvid=?", id).Scan(&app); e != nil {
		return e
	}
	blob, e := s.seal(nil, []byte("otp:"+app+":"+strconv.FormatUint(uint64(id), 10)))
	if e != nil {
		return e
	}
	if hash == nil {
		_, e = tx.ExecContext(ctx, "UPDATE accounts SET otp_server_id=0,otp_cipher=?,otp_expires_at=0,credential_epoch=credential_epoch+1 WHERE pvid=?", blob, id)
	} else {
		_, e = tx.ExecContext(ctx, "UPDATE accounts SET otp_server_id=0,vs_hash=?,otp_cipher=?,otp_expires_at=0,credential_epoch=credential_epoch+1 WHERE pvid=?", hash, blob, id)
	}
	return e
}

func (s *SQLite) EncryptEmptyOTP(app string, id uint32) ([]byte, error) {
	return s.seal(nil, []byte("otp:"+app+":"+strconv.FormatUint(uint64(id), 10)))
}

// Verify and issue a linking capability under one SQLite transaction; checking
// OTP before opening the transaction could race a login, freeze or revocation.
func (s *SQLite) VerifyOTPTx(ctx context.Context, tx *sql.Tx, app string, id uint32, otp string, now time.Time) (int64, error) {
	var storedApp string
	var blob []byte
	var epoch, expires int64
	var frozen bool
	var resume sql.NullInt64
	e := tx.QueryRowContext(ctx, "SELECT app_code,otp_cipher,otp_expires_at,credential_epoch,frozen,resume_at FROM accounts WHERE pvid=?", id).Scan(&storedApp, &blob, &expires, &epoch, &frozen, &resume)
	if e != nil {
		return 0, accounts.ErrCredentials
	}
	if app != storedApp || now.Unix() >= expires || (frozen && (!resume.Valid || now.Unix() < resume.Int64)) {
		return 0, accounts.ErrCredentials
	}
	record := accounts.Record{Account: accounts.Account{PVID: id, AppCode: app}, OTPExpiresAt: time.Unix(expires, 0)}
	plain, e := s.open(blob, otpAAD(record))
	if e != nil {
		return 0, e
	}
	defer clear(plain)
	want := sha256.Sum256(plain)
	got := sha256.Sum256([]byte(otp))
	if subtle.ConstantTimeCompare(want[:], got[:]) != 1 {
		return 0, accounts.ErrCredentials
	}
	return epoch, nil
}
