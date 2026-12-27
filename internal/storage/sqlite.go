// SPDX-License-Identifier: GPL-3.0-only

// Package storage supplies the default, single-process SQLite account adapter.
package storage

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/region"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"modernc.org/sqlite"
	"os"
	"path/filepath"
	"time"
)

type SQLite struct {
	db   *sql.DB
	aead cipher.AEAD
}

func Open(path string, key []byte) (*SQLite, error) {
	if len(key) != 32 {
		return nil, errors.New("storage key must contain 32 bytes")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, statement := range []string{"PRAGMA journal_mode=WAL", "PRAGMA synchronous=FULL", "PRAGMA busy_timeout=5000", "PRAGMA foreign_keys=ON", "PRAGMA secure_delete=ON",
		`CREATE TABLE IF NOT EXISTS reserved_pvids(pvid INTEGER PRIMARY KEY CHECK(pvid>0 AND pvid<=4294967295))`,
		`CREATE TABLE IF NOT EXISTS accounts(pvid INTEGER PRIMARY KEY REFERENCES reserved_pvids(pvid),app_code TEXT NOT NULL,nickname TEXT NOT NULL,created_at INTEGER NOT NULL,vs_hash BLOB NOT NULL UNIQUE CHECK(length(vs_hash)=32),otp_cipher BLOB NOT NULL,otp_expires_at INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE IF NOT EXISTS settings(name TEXT PRIMARY KEY,value BLOB NOT NULL)`} {
		if _, err = db.Exec(statement); err != nil {
			db.Close()
			return nil, err
		}
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		db.Close()
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		db.Close()
		return nil, err
	}
	s := &SQLite{db, aead}
	var check []byte
	err = db.QueryRow("SELECT value FROM settings WHERE name='key_check'").Scan(&check)
	if errors.Is(err, sql.ErrNoRows) {
		check, err = s.seal([]byte("platformv-account-store-v1"), []byte("key_check"))
		if err == nil {
			_, err = db.Exec("INSERT INTO settings VALUES('key_check',?)", check)
		}
	} else if err == nil {
		var plain []byte
		plain, err = s.open(check, []byte("key_check"))
		if err == nil && string(plain) != "platformv-account-store-v1" {
			err = errors.New("wrong storage key")
		}
		clear(plain)
	}
	if err != nil {
		db.Close()
		return nil, errors.New("unable to open encrypted account store")
	}
	if err = s.ensureOTPExpiry(); err != nil {
		db.Close()
		return nil, err
	}
	if err = s.ensurePlayerSchema(); err != nil {
		db.Close()
		return nil, err
	}
	if err = s.ensureGameSessions(); err != nil {
		db.Close()
		return nil, err
	}
	if err = s.ensureNicknameSchema(); err != nil {
		db.Close()
		return nil, err
	}
	if err = s.ensureAccountKinds(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Provisioning recorded a trusted source on the original roster. Use it
// once, before any nickname changes can decouple a name from its origin.
// Neither a player's spelling nor an administrative freeze identifies an NPC.
func (s *SQLite) ensureAccountKinds() error {
	return s.Transaction(context.Background(), func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('accounts') WHERE name='account_kind')").Scan(&exists); err != nil {
			return err
		}
		if !exists {
			if _, err := tx.Exec(`ALTER TABLE accounts ADD COLUMN account_kind TEXT NOT NULL DEFAULT 'player' CHECK(account_kind IN ('player','synthetic'))`); err != nil {
				return err
			}
			if _, err := tx.Exec(`ALTER TABLE accounts ADD COLUMN operator_note TEXT NOT NULL DEFAULT '' CHECK(length(operator_note)<=1000 AND instr(operator_note,char(0))=0)`); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE accounts SET account_kind='synthetic',operator_note='This NPC was made for the fixture server.'
 WHERE pvid IN (SELECT pvid FROM nickname_claims WHERE source='fixture-world-npc-v1')`); err != nil {
				return err
			}
		}
		// Keep discovery and reporting separate from direct profile resolution.
		_, err := tx.Exec(`CREATE VIEW IF NOT EXISTS player_directory AS
 SELECT pvid,nickname,created_at FROM accounts WHERE account_kind='player'`)
		return err
	})
}

// Existing stores acquire an expiry column with zero for old credentials.
// Those legacy OTPs fail validation until a vs_token login issues a fresh OTP;
// we never manufacture an issuance date or extend an unknown credential lifetime.
func (s *SQLite) ensureOTPExpiry() error {
	rows, err := s.db.Query("PRAGMA table_info(accounts)")
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var id, notNull, primary int
		var name, kind string
		var defaultValue any
		if err = rows.Scan(&id, &name, &kind, &notNull, &defaultValue, &primary); err != nil {
			rows.Close()
			return err
		}
		if name == "otp_expires_at" {
			found = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if !found {
		_, err = s.db.Exec("ALTER TABLE accounts ADD COLUMN otp_expires_at INTEGER NOT NULL DEFAULT 0")
	}
	return err
}
func (s *SQLite) Close() error                   { return s.db.Close() }
func (s *SQLite) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }
func (s *SQLite) seal(plain, aad []byte) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.aead.Seal(nonce, nonce, plain, aad), nil
}
func (s *SQLite) open(blob, aad []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	if len(blob) < n {
		return nil, errors.New("invalid ciphertext")
	}
	return s.aead.Open(nil, blob[:n], blob[n:], aad)
}
func aad(account accounts.Account) []byte {
	return []byte(fmt.Sprintf("otp:%s:%d", account.AppCode, account.PVID))
}
func otpAAD(record accounts.Record) []byte {
	// Zero is the pre-expiry schema's legacy ciphertext format. New credentials
	// bind their expiry to the authenticated ciphertext so it cannot be extended
	// by editing the timestamp alone.
	if record.OTPExpiresAt.IsZero() || record.OTPExpiresAt.Unix() == 0 {
		return aad(record.Account)
	}
	return []byte(fmt.Sprintf("otp:%s:%d:expires:%d", record.Account.AppCode, record.Account.PVID, record.OTPExpiresAt.Unix()))
}
func constraint(err error) bool { var e *sqlite.Error; return errors.As(err, &e) && e.Code()&255 == 19 }

// Insert reserves PVID and writes credentials in one durable transaction. A
// later account deletion must retain reserved_pvids to prevent ID reassignment.
func (s *SQLite) Insert(ctx context.Context, record accounts.Record) error {
	blob, err := s.seal([]byte(record.OTP), otpAAD(record))
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT INTO reserved_pvids VALUES(?)", int64(record.Account.PVID)); err == nil {
		_, err = tx.ExecContext(ctx, "INSERT INTO accounts(pvid,app_code,nickname,created_at,vs_hash,otp_cipher,otp_expires_at) VALUES(?,?,?,?,?,?,?)", int64(record.Account.PVID), record.Account.AppCode, record.Account.Nickname, record.Account.CreatedAt.Unix(), record.VSHash[:], []byte{}, 0)
	}
	if constraint(err) {
		return accounts.ErrConflict
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO account_coverage VALUES(?,?)", record.Account.PVID, record.Account.CreatedAt.Unix()); err != nil {
		return err
	}
	if err = s.RegisterNicknameTx(ctx, tx, record.Account.PVID, record.Account.Nickname); err != nil {
		if constraint(err) {
			return accounts.ErrConflict
		}
		return err
	}
	if err = recordActivity(ctx, tx, record.Account.PVID, record.Account.CreatedAt); err != nil {
		return err
	}
	if err = installSession(ctx, tx, record, blob); err != nil {
		return err
	}
	if err = region.ApplyLogin(ctx, tx, record.Account.PVID, record.Account.CreatedAt); err != nil {
		return err
	}
	if err = recordVisit(ctx, tx, record.Account.PVID, record.Account.CreatedAt); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *SQLite) Lookup(ctx context.Context, id uint32) (accounts.Record, error) {
	var record accounts.Record
	var pvid int64
	var created, expires int64
	var frozen bool
	var resume sql.NullInt64
	var hash, blob []byte
	err := s.db.QueryRowContext(ctx, `SELECT a.pvid,coalesce(nullif(?,''),a.app_code),a.nickname,a.created_at,a.vs_hash,g.otp_cipher,coalesce(g.otp_expires_at,0),a.credential_epoch,a.frozen,a.resume_at
    FROM accounts a LEFT JOIN game_sessions g ON g.pvid=a.pvid AND g.app_code=coalesce(nullif(?,''),a.app_code)
    WHERE a.pvid=?`, accounts.SelectedApp(ctx), accounts.SelectedApp(ctx), int64(id)).Scan(&pvid, &record.Account.AppCode, &record.Account.Nickname, &created, &hash, &blob, &expires, &record.Epoch, &frozen, &resume)
	if errors.Is(err, sql.ErrNoRows) {
		return record, accounts.ErrNotFound
	}
	if err != nil {
		return record, err
	}
	record.Frozen = frozen
	if resume.Valid {
		at := time.Unix(resume.Int64, 0).UTC()
		record.ResumeAt = &at
	}
	record.Account.PVID = uint32(pvid)
	record.Account.CreatedAt = time.Unix(created, 0).UTC()
	record.OTPExpiresAt = time.Unix(expires, 0).UTC()
	copy(record.VSHash[:], hash)
	if expires == 0 {
		return record, nil
	}
	plain, err := s.open(blob, otpAAD(record))
	if err != nil {
		return record, errors.New("account credential integrity failure")
	}
	defer clear(plain)
	record.OTP = string(plain)
	return record, nil
}

func (s *SQLite) RotateOTP(ctx context.Context, record accounts.Record) error {
	blob, err := s.seal([]byte(record.OTP), otpAAD(record))
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// This transaction also writes the session, so a concurrent revocation
	// cannot commit between checking the verifier and publishing this login.
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM accounts WHERE pvid=? AND vs_hash=? AND credential_epoch=? AND (frozen=0 OR resume_at<=?))`,
		record.Account.PVID, record.VSHash[:], record.Epoch, record.LoginAt.Unix()).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return accounts.ErrCredentials
	}
	if err = installSession(ctx, tx, record, blob); err != nil {
		return err
	}
	at := record.LoginAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	if err = recordActivity(ctx, tx, record.Account.PVID, at); err != nil {
		return err
	}
	if err = region.ApplyLogin(ctx, tx, record.Account.PVID, at); err != nil {
		return err
	}
	if err = recordVisit(ctx, tx, record.Account.PVID, at); err != nil {
		return err
	}
	return tx.Commit()
}
