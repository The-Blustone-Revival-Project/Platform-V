// SPDX-License-Identifier: GPL-3.0-only
package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"strconv"
	"time"

	"blustone-platformv/internal/accounts"
)

// Upgrade once under the same transaction as the data copy. The old columns
// remain for schema compatibility but never hold a live credential again.
func (s *SQLite) ensureGameSessions() error {
	ctx := context.Background()
	return s.Transaction(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`CREATE TABLE IF NOT EXISTS account_games(pvid INTEGER NOT NULL REFERENCES accounts(pvid) ON DELETE CASCADE,app_code TEXT NOT NULL,PRIMARY KEY(pvid,app_code))`,
			`INSERT OR IGNORE INTO account_games SELECT pvid,app_code FROM accounts`,
			`CREATE TRIGGER IF NOT EXISTS account_initial_game AFTER INSERT ON accounts BEGIN INSERT INTO account_games VALUES(NEW.pvid,NEW.app_code); END`,
			`CREATE TABLE IF NOT EXISTS game_sessions(
              pvid INTEGER NOT NULL REFERENCES accounts(pvid) ON DELETE CASCADE,
              app_code TEXT NOT NULL,world_id INTEGER NOT NULL,otp_cipher BLOB NOT NULL,
              otp_expires_at INTEGER NOT NULL,login_generation INTEGER NOT NULL,
              family_hash BLOB, binding_hash BLOB, PRIMARY KEY(pvid,app_code))`,
			`CREATE TABLE IF NOT EXISTS chat_language(pvid INTEGER,app_code TEXT,language TEXT,grant_id TEXT,PRIMARY KEY(pvid,app_code),FOREIGN KEY(pvid,app_code) REFERENCES game_sessions(pvid,app_code) ON DELETE CASCADE)`,
			`CREATE TABLE IF NOT EXISTS chat_revocations(id TEXT PRIMARY KEY, at INTEGER)`,
			`CREATE TRIGGER IF NOT EXISTS chat_replace BEFORE UPDATE ON game_sessions BEGIN
 INSERT OR IGNORE INTO chat_revocations SELECT grant_id,unixepoch() FROM chat_language WHERE pvid=old.pvid AND app_code=old.app_code;
 DELETE FROM chat_language WHERE pvid=old.pvid AND app_code=old.app_code;END`,
			`CREATE TRIGGER IF NOT EXISTS chat_end BEFORE DELETE ON game_sessions BEGIN
 INSERT OR IGNORE INTO chat_revocations SELECT grant_id,unixepoch() FROM chat_language WHERE pvid=old.pvid AND app_code=old.app_code;END`,
			`CREATE INDEX IF NOT EXISTS login_family ON game_sessions(family_hash) WHERE family_hash IS NOT NULL`,
			`INSERT OR IGNORE INTO game_sessions(pvid,app_code,world_id,otp_cipher,otp_expires_at,login_generation)
              SELECT pvid,app_code,otp_server_id,otp_cipher,otp_expires_at,1 FROM accounts WHERE otp_expires_at>0`,
			`UPDATE accounts SET otp_cipher=X'',otp_expires_at=0,otp_server_id=0 WHERE otp_expires_at<>0 OR length(otp_cipher)>0 OR otp_server_id<>0`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	})
}

// The same domain and canonical decimal ID are used by Transport. Only the
// digest of the world alias is retained. A partner never receives the family.
func worldBinding(family [32]byte, world int32) []byte {
	mac := hmac.New(sha256.New, family[:])
	mac.Write([]byte("blustone/session/v2\x00world:" + strconv.Itoa(int(world))))
	return mac.Sum(nil)
}
func installSession(ctx context.Context, tx *sql.Tx, r accounts.Record, blob []byte) error {
	id, app, world := r.Account.PVID, r.Account.AppCode, accounts.SelectedServer(ctx)
	if _, e := tx.ExecContext(ctx, "INSERT OR IGNORE INTO account_games VALUES(?,?)", id, app); e != nil {
		return e
	}
	if accounts.PlatformExclusive(ctx) {
		if _, e := tx.ExecContext(ctx, "DELETE FROM game_sessions WHERE pvid=? AND app_code<>?", id, app); e != nil {
			return e
		}
	}
	var familyHash, bindingHash []byte
	if f, ok := accounts.Family(ctx); ok {
		if world <= 0 {
			return accounts.ErrCredentials
		}
		root := sha256.Sum256(f[:])
		hash := sha256.Sum256(worldBinding(f, world))
		familyHash, bindingHash = root[:], hash[:]
		// Account switch on one transport must not authorize the previous player.
		if _, e := tx.ExecContext(ctx, "UPDATE game_sessions SET family_hash=NULL,binding_hash=NULL WHERE family_hash=? AND pvid<>?", familyHash, id); e != nil {
			return e
		}
	}
	_, e := tx.ExecContext(ctx, `INSERT INTO game_sessions(pvid,app_code,world_id,otp_cipher,otp_expires_at,login_generation,family_hash,binding_hash)
        VALUES(?,?,?,?,?,1,?,?) ON CONFLICT(pvid,app_code) DO UPDATE SET
        world_id=excluded.world_id, otp_cipher=excluded.otp_cipher,otp_expires_at=excluded.otp_expires_at,
        login_generation=game_sessions.login_generation+1,family_hash=excluded.family_hash,binding_hash=excluded.binding_hash`,
		id, app, world, blob, r.OTPExpiresAt.Unix(), familyHash, bindingHash)
	if e == nil {
		lang, _ := ctx.Value(chatLanguage{}).(string)
		_, e = tx.ExecContext(ctx, "INSERT OR REPLACE INTO chat_language VALUES(?,?,?,lower(hex(randomblob(32))))", id, app, lang)
	}
	return e
}

type chatLanguage struct{}

func WithChatLanguage(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, chatLanguage{}, lang)
}

// ValidateGameTx checks the current game and world in the same snapshot as
// the account lifecycle and requested context. The alias branch is available
// only to the private validator for the stock equipment operation.
func (s *SQLite) ValidateGameTx(ctx context.Context, tx *sql.Tx, app string, id uint32, world int32, otp, alias string, now time.Time) (int64, error) {
	var blob, binding []byte
	var epoch, expires int64
	var frozen bool
	var resume sql.NullInt64
	var selected int32
	e := tx.QueryRowContext(ctx, `SELECT g.otp_cipher,g.otp_expires_at,g.world_id,g.binding_hash,a.credential_epoch,a.frozen,a.resume_at
        FROM accounts a JOIN game_sessions g USING(pvid) WHERE a.pvid=? AND g.app_code=?`, id, app).
		Scan(&blob, &expires, &selected, &binding, &epoch, &frozen, &resume)
	if errors.Is(e, sql.ErrNoRows) {
		return 0, accounts.ErrCredentials
	}
	if e != nil {
		return 0, e
	}
	if now.Unix() >= expires || (frozen && (!resume.Valid || now.Unix() < resume.Int64)) || (world != 0 && selected != world) {
		return 0, accounts.ErrCredentials
	}
	// Authenticate the stored expiry even on the session-only path.
	record := accounts.Record{Account: accounts.Account{PVID: id, AppCode: app}, OTPExpiresAt: time.Unix(expires, 0)}
	plain, e := s.open(blob, otpAAD(record))
	if e != nil {
		return 0, e
	}
	defer clear(plain)
	if alias != "" {
		value, e := hex.DecodeString(alias)
		hash := sha256.Sum256(value)
		if e != nil || len(value) != 32 || otp != "" || world <= 0 || subtle.ConstantTimeCompare(hash[:], binding) != 1 {
			return 0, accounts.ErrCredentials
		}
		return epoch, nil
	}
	if otp == "" {
		return 0, accounts.ErrCredentials
	}
	want, got := sha256.Sum256(plain), sha256.Sum256([]byte(otp))
	if subtle.ConstantTimeCompare(want[:], got[:]) != 1 {
		return 0, accounts.ErrCredentials
	}
	return epoch, nil
}
