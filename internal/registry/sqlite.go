// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Repository serializes a small registry snapshot and administrative changes.
// Account credentials are deliberately not accessible through this repository.
// Alternative adapters must commit state, audit and idempotency atomically.
type Repository interface {
	Read(context.Context) (State, error)
	PurgeAudit(context.Context, time.Time) (int64, error)
	Change(context.Context, Command, func(*State) (any, error)) (Reply, error)
	System(context.Context, func(*State) error) error
	EraseOwner(context.Context, string, time.Time) error
}
type Command struct {
	Actor, Key, Action, Target string
	Fingerprint                [32]byte
	Expected                   uint64
	Now                        time.Time
}
type Reply struct {
	Data     json.RawMessage `json:"data"`
	Revision uint64          `json:"revision"`
	Replayed bool            `json:"-"`
}
type SQLite struct{ db *sql.DB }

func Open(path string, owners []string) (*SQLite, error) {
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
	ok := false
	defer func() {
		if !ok {
			db.Close()
		}
	}()
	for _, q := range []string{"PRAGMA journal_mode=WAL", "PRAGMA synchronous=FULL", "PRAGMA busy_timeout=5000",
		`CREATE TABLE IF NOT EXISTS registry_state(id INTEGER PRIMARY KEY CHECK(id=1),body BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS registry_operations(actor TEXT NOT NULL,key TEXT NOT NULL,fingerprint BLOB NOT NULL,reply BLOB NOT NULL,created_at INTEGER NOT NULL,PRIMARY KEY(actor,key))`,
		`CREATE TABLE IF NOT EXISTS registry_audit(sequence INTEGER PRIMARY KEY AUTOINCREMENT,at INTEGER NOT NULL,actor TEXT NOT NULL,action TEXT NOT NULL,target TEXT NOT NULL,revision INTEGER NOT NULL)`} {
		if _, err = db.Exec(q); err != nil {
			return nil, err
		}
	}
	var count int
	if err = db.QueryRow("SELECT count(*) FROM registry_state").Scan(&count); err != nil {
		return nil, err
	}
	if count == 0 {
		s, e := initial(owners)
		if e != nil {
			return nil, e
		}
		b, e := json.Marshal(s)
		if e != nil {
			return nil, e
		}
		if _, err = db.Exec("INSERT INTO registry_state VALUES(1,?)", b); err != nil {
			return nil, err
		}
	}
	ok = true
	return &SQLite{db}, nil
}
func (s *SQLite) Close() error { return s.db.Close() }
func read(row *sql.Row) (State, error) {
	var b []byte
	var st State
	if err := row.Scan(&b); err != nil {
		return st, err
	}
	err := json.Unmarshal(b, &st)
	return st, err
}
func (s *SQLite) Read(ctx context.Context) (State, error) {
	return read(s.db.QueryRowContext(ctx, "SELECT body FROM registry_state WHERE id=1"))
}
func save(ctx context.Context, tx *sql.Tx, st State) error {
	b, e := json.Marshal(st)
	if e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, "UPDATE registry_state SET body=? WHERE id=1", b)
	return e
}

func (s *SQLite) Change(ctx context.Context, c Command, change func(*State) (any, error)) (Reply, error) {
	var result Reply
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	st, err := read(tx.QueryRowContext(ctx, "SELECT body FROM registry_state WHERE id=1"))
	if err != nil {
		return result, err
	}
	if st.Roles[c.Actor] != PVOwner && st.Roles[c.Actor] != ServerOwner {
		return result, fail(403, "forbidden", "An administrative role is required")
	}
	// Retry receipts do not bypass current permissions. Tombstones retain owner
	// identity so an authorized DELETE retry can still return its original reply.
	if c.Action == "principal.role" || c.Action == "settings.update" || c.Action == "server.transfer" || c.Action == "server.crowded" || c.Action == "server.new" {
		if e := pv(&st, c.Actor); e != nil {
			return result, e
		}
	}
	if strings.HasPrefix(c.Action, "server.") && c.Action != "server.create" && (st.Roles[c.Actor] != PVOwner || c.Action == "server.agreement.accept") {
		id, e := strconv.ParseInt(c.Target, 10, 32)
		v, ok := st.Servers[int32(id)]
		if e != nil || !ok || v.Owner != c.Actor {
			return result, fail(403, "forbidden", "This server belongs to another owner")
		}
	}
	var fingerprint, body []byte
	err = tx.QueryRowContext(ctx, "SELECT fingerprint,reply FROM registry_operations WHERE actor=? AND key=? AND created_at>?", c.Actor, c.Key, c.Now.Add(-7*24*time.Hour).Unix()).Scan(&fingerprint, &body)
	if err == nil {
		if string(fingerprint) != string(c.Fingerprint[:]) {
			return result, fail(409, "idempotency_conflict", "Idempotency key was used for another request")
		}
		if err = json.Unmarshal(body, &result); err != nil {
			return result, err
		}
		result.Replayed = true
		return result, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	if st.Revision != c.Expected {
		return result, fail(412, "revision_conflict", "Reload the registry revision and review the change")
	}
	data, err := change(&st)
	if err != nil {
		return result, err
	}
	st.Revision++
	result.Data, err = json.Marshal(data)
	if err != nil {
		return result, err
	}
	result.Revision = st.Revision
	if err = save(ctx, tx, st); err != nil {
		return result, err
	}
	body, err = json.Marshal(result)
	if err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM registry_operations WHERE created_at<=?", c.Now.Add(-7*24*time.Hour).Unix()); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO registry_operations VALUES(?,?,?,?,?)", c.Actor, c.Key, c.Fingerprint[:], body, c.Now.Unix()); err != nil {
		return result, err
	}
	auditTarget := c.Target
	if c.Action == "server.create" {
		var created struct {
			Server Server `json:"server"`
		}
		if json.Unmarshal(result.Data, &created) == nil {
			auditTarget = target(created.Server.ID)
		}
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO registry_audit(at,actor,action,target,revision) VALUES(?,?,?,?,?)", c.Now.Unix(), c.Actor, c.Action, auditTarget, st.Revision); err != nil {
		return result, err
	}
	return result, tx.Commit()
}

// System updates observed health without changing the configuration revision.
// This prevents routine probes from creating spurious If-Match conflicts.
func (s *SQLite) System(ctx context.Context, change func(*State) error) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	st, e := read(tx.QueryRowContext(ctx, "SELECT body FROM registry_state WHERE id=1"))
	if e != nil {
		return e
	}
	if e = change(&st); e != nil {
		return e
	}
	if e = save(ctx, tx, st); e != nil {
		return e
	}
	return tx.Commit()
}
func Fingerprint(method, path string, body []byte) [32]byte {
	return sha256.Sum256(append([]byte(method+"\n"+path+"\n"), body...))
}

// PurgeAudit removes expired identifying history without changing catalog state
// or creating another audit row. Backups follow their own expiry schedule.
func (s *SQLite) PurgeAudit(ctx context.Context, cutoff time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, "DELETE FROM registry_audit WHERE at<=?", cutoff.Unix())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
