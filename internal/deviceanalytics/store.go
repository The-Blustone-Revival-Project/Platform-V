// SPDX-License-Identifier: GPL-3.0-only
package deviceanalytics

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// Collector owns two independent databases. Its outbox holds approved rows only;
// no account identifiers, exact observation timestamps or device IDs are stored.
// Run exactly one collector per collection database/key directory.
type Collector struct {
	mu          sync.Mutex
	db, reports *sql.DB
	keys        string
	cfg         Config
	Now         func() time.Time
	queue       chan observation
}
type observation struct {
	id    string
	attrs attributes
	at    time.Time
}

type active struct {
	Start, End int64
	Period     string
	Minimum    int
}

func (c *Collector) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

func openDB(path string) (*sql.DB, error) {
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
	// DELETE journaling permits an independent read-only reporter without shared
	// writable WAL files. Raw attributes remain encrypted even in rollback pages.
	for _, q := range []string{"PRAGMA journal_mode=DELETE", "PRAGMA synchronous=FULL", "PRAGMA secure_delete=ON", "PRAGMA busy_timeout=1000"} {
		if _, err = db.Exec(q); err != nil {
			db.Close()
			return nil, err
		}
	}
	return db, nil
}
func Open(collectionDir, keyDir, reportDir string, cfg Config) (*Collector, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	for _, dir := range []string{collectionDir, keyDir, reportDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
	}
	dirs := []string{collectionDir, keyDir, reportDir}
	for i := range dirs {
		p, e := filepath.EvalSymlinks(dirs[i])
		if e != nil {
			return nil, e
		}
		dirs[i], e = filepath.Abs(p)
		if e != nil {
			return nil, e
		}
	}
	for i := range dirs {
		for j := i + 1; j < len(dirs); j++ {
			a, b := dirs[i], dirs[j]
			if a == b || strings.HasPrefix(a, b+string(filepath.Separator)) || strings.HasPrefix(b, a+string(filepath.Separator)) {
				return nil, errors.New("analytics directories must be disjoint")
			}
		}
	}
	db, err := openDB(filepath.Join(collectionDir, "collection.db"))
	if err != nil {
		return nil, err
	}
	reports, err := openDB(filepath.Join(reportDir, "reports.db"))
	if err != nil {
		db.Close()
		return nil, err
	}
	c := &Collector{db: db, reports: reports, keys: keyDir, cfg: cfg, queue: make(chan observation, 256)}
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS active(id INTEGER PRIMARY KEY CHECK(id=1),start INTEGER NOT NULL,end INTEGER NOT NULL,period TEXT NOT NULL,minimum INTEGER NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS observations(pseudonym TEXT PRIMARY KEY,payload BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS control(id INTEGER PRIMARY KEY CHECK(id=1),watermark INTEGER NOT NULL)`,
		`INSERT OR IGNORE INTO control VALUES(1,0)`,
		`CREATE TABLE IF NOT EXISTS outbox(start INTEGER PRIMARY KEY,end INTEGER NOT NULL,payload BLOB NOT NULL)`,
	} {
		if _, err = db.Exec(q); err != nil {
			c.Close()
			return nil, err
		}
	}
	if _, err = reports.Exec(`CREATE TABLE IF NOT EXISTS reports(start INTEGER PRIMARY KEY,end INTEGER NOT NULL,payload BLOB NOT NULL)`); err != nil {
		c.Close()
		return nil, err
	}
	// Never delete a still-active key here. Tick handles expiry before collection.
	var a active
	e := c.load(context.Background(), &a)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		c.Close()
		return nil, e
	}
	if err = c.cleanKeys(a.Start); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}
func (c *Collector) Close() error {
	a := c.db.Close()
	b := c.reports.Close()
	return errors.Join(a, b)
}
func (c *Collector) load(ctx context.Context, a *active) error {
	return c.db.QueryRowContext(ctx, "SELECT start,end,period,minimum FROM active WHERE id=1").Scan(&a.Start, &a.End, &a.Period, &a.Minimum)
}
func (c *Collector) keyPath(start int64) string {
	return filepath.Join(c.keys, fmt.Sprintf("period-%d.key", start))
}
func (c *Collector) cleanKeys(keep int64) error {
	entries, err := os.ReadDir(c.keys)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		stamp, parseErr := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(name, "period-"), ".key"), 10, 64)
		owned := parseErr == nil && stamp > 0 && name == fmt.Sprintf("period-%d.key", stamp)
		if !e.IsDir() && owned && name != fmt.Sprintf("period-%d.key", keep) {
			if err = os.Remove(filepath.Join(c.keys, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
func derive(key []byte, purpose string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("platformv-device-analytics-v1\x00" + purpose))
	return h.Sum(nil)
}
func encryptor(key []byte) (cipher.AEAD, error) {
	k := derive(key, "encryption")
	defer clear(k)
	b, e := aes.NewCipher(k)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCM(b)
}

// Observe is best-effort and takes only device ID/extra_data. Account identity
// and credentials cannot enter through this interface. First observation wins;
// later logins never add a second contribution or overwrite the device profile.
func (c *Collector) Observe(ctx context.Context, deviceID, extra string) error {
	id := strings.TrimSpace(deviceID)
	if id == "" || len(id) > 256 || strings.EqualFold(id, "unknown") || id == "00000000-0000-0000-0000-000000000000" {
		return nil
	}
	attrs, ok := normalize(extra)
	if !ok {
		return nil
	}
	return c.observe(ctx, id, attrs, c.now())
}

// Enqueue keeps disk work off login. Clone the ID so a queued string cannot keep
// the original account form (and its credentials) alive through a backing buffer.
// Only the normalized attributes enter this bounded volatile queue.
func (c *Collector) Enqueue(ctx context.Context, deviceID, extra string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	id := strings.TrimSpace(deviceID)
	if id == "" || len(id) > 256 || strings.EqualFold(id, "unknown") || id == "00000000-0000-0000-0000-000000000000" {
		return nil
	}
	attrs, ok := normalize(extra)
	if !ok {
		return nil
	}
	select {
	case c.queue <- observation{strings.Clone(id), attrs, c.now()}:
	default:
	}
	return nil
}
func (c *Collector) observe(ctx context.Context, id string, attrs attributes, observedAt time.Time) error {
	// Period finalisation can be expensive. Never make account login wait for it.
	if !c.mu.TryLock() {
		return nil
	}
	defer c.mu.Unlock()
	if e := c.initialise(ctx); e != nil {
		return e
	}
	var a active
	err := c.load(ctx, &a)
	if errors.Is(err, sql.ErrNoRows) {
		start, end := window(c.now(), c.cfg.Period)
		var watermark int64
		if err = c.db.QueryRowContext(ctx, "SELECT watermark FROM control WHERE id=1").Scan(&watermark); err != nil {
			return err
		}
		// Initial collection and calendar schedule changes wait for a full window.
		if start.Unix() < watermark {
			return nil
		}
		a = active{start.Unix(), end.Unix(), c.cfg.Period, c.cfg.Minimum}
		if err = c.create(ctx, a); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if observedAt.Unix() < a.Start || observedAt.Unix() >= a.End || c.now().Unix() < a.Start || c.now().Unix() >= a.End {
		return nil
	} // Tick expires it; don't admit late records.
	key, err := os.ReadFile(c.keyPath(a.Start))
	if err != nil {
		return err
	}
	defer clear(key)
	if len(key) != 32 {
		return errors.New("invalid period key")
	}
	identityKey := derive(key, "identity")
	defer clear(identityKey)
	mac := hmac.New(sha256.New, identityKey)
	mac.Write([]byte(id))
	pseudo := hex.EncodeToString(mac.Sum(nil))
	var exists int
	err = c.db.QueryRowContext(ctx, "SELECT 1 FROM observations WHERE pseudonym=?", pseudo).Scan(&exists)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var count int
	if err = c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM observations").Scan(&count); err != nil {
		return err
	}
	if count >= 100000 {
		return nil
	}
	plain, _ := json.Marshal(attrs)
	defer clear(plain)
	aead, err := encryptor(key)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return err
	}
	payload := aead.Seal(nonce, nonce, plain, []byte(pseudo))
	_, err = c.db.ExecContext(ctx, "INSERT OR IGNORE INTO observations VALUES(?,?)", pseudo, payload)
	return err
}
func (c *Collector) create(ctx context.Context, a active) error {
	key := make([]byte, 32)
	defer clear(key)
	if _, e := rand.Read(key); e != nil {
		return e
	}
	f, e := os.OpenFile(c.keyPath(a.Start), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(key)
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e == nil {
		e = closeErr
	}
	if e != nil {
		os.Remove(c.keyPath(a.Start))
		return e
	}
	_, e = c.db.ExecContext(ctx, "INSERT INTO active VALUES(1,?,?,?,?)", a.Start, a.End, a.Period, a.Minimum)
	if e != nil {
		os.Remove(c.keyPath(a.Start))
	}
	return e
}

func aggregate(a active, items []attributes) []Row {
	result := []Row{}
	if len(items) < a.Minimum {
		return result
	}
	counts := map[string]map[string]int{}
	for _, v := range items {
		for d, b := range v {
			if counts[d] == nil {
				counts[d] = map[string]int{}
			}
			counts[d][b]++
		}
	}
	dims := []string{}
	for d := range counts {
		dims = append(dims, d)
	}
	sort.Strings(dims)
	for _, d := range dims {
		safe := true
		for _, n := range counts[d] {
			if n < a.Minimum {
				safe = false
			}
		}
		// Suppress the whole dimension: no remainder/total can reveal a small cell.
		if !safe {
			continue
		}
		buckets := []string{}
		for b := range counts[d] {
			buckets = append(buckets, b)
		}
		sort.Strings(buckets)
		for _, b := range buckets {
			result = append(result, Row{time.Unix(a.Start, 0).UTC(), time.Unix(a.End, 0).UTC(), a.Period, a.Minimum, d, b, counts[d][b]})
		}
	}
	return result
}

func (c *Collector) compute(ctx context.Context, a active) ([]byte, error) {
	key, e := os.ReadFile(c.keyPath(a.Start))
	if e != nil {
		return nil, e
	}
	defer clear(key)
	if len(key) != 32 {
		return nil, errors.New("invalid period key")
	}
	aead, e := encryptor(key)
	if e != nil {
		return nil, e
	}
	rows, e := c.db.QueryContext(ctx, "SELECT pseudonym,payload FROM observations")
	if e != nil {
		return nil, e
	}
	items := []attributes{}
	for rows.Next() {
		var pseudo string
		var b []byte
		if e = rows.Scan(&pseudo, &b); e != nil {
			break
		}
		if len(b) < aead.NonceSize() {
			e = errors.New("invalid observation")
			break
		}
		var plain []byte
		plain, e = aead.Open(nil, b[:aead.NonceSize()], b[aead.NonceSize():], []byte(pseudo))
		if e != nil {
			break
		}
		var v attributes
		e = json.Unmarshal(plain, &v)
		clear(plain)
		if e != nil {
			break
		}
		items = append(items, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return nil, e
	}
	return json.Marshal(aggregate(a, items))
}
func (c *Collector) finalise(ctx context.Context, a active) (err error) {
	// Expired keys are destroyed even if aggregation/publication fails. A damaged
	// period loses its report rather than extending retention of decryptable data.
	defer func() { err = errors.Join(err, c.cleanKeys(0)) }()
	payload, computeErr := c.compute(ctx, a)
	if computeErr != nil {
		payload = []byte("[]")
	}

	// Approved-only outbox and raw-record erasure share one durable transaction.
	// Publication may fail/retry independently, without extending raw retention.
	tx, e := c.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO outbox VALUES(?,?,?)", []any{a.Start, a.End, payload}},
		{"DELETE FROM observations", nil}, {"DELETE FROM active", nil},
		{"UPDATE control SET watermark=? WHERE id=1", []any{a.End}},
	} {
		if _, e = tx.ExecContext(ctx, q.sql, q.args...); e != nil {
			return e
		}
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	return computeErr
}
func (c *Collector) publish(ctx context.Context) error {
	rows, e := c.db.QueryContext(ctx, "SELECT start,end,payload FROM outbox ORDER BY start")
	if e != nil {
		return e
	}
	type pending struct {
		start, end int64
		payload    []byte
	}
	work := []pending{}
	for rows.Next() {
		var p pending
		if e = rows.Scan(&p.start, &p.end, &p.payload); e != nil {
			break
		}
		work = append(work, p)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return e
	}
	for _, p := range work {
		if _, e = c.reports.ExecContext(ctx, "INSERT OR IGNORE INTO reports VALUES(?,?,?)", p.start, p.end, p.payload); e != nil {
			return e
		}
		var existing []byte
		if e = c.reports.QueryRowContext(ctx, "SELECT payload FROM reports WHERE start=?", p.start).Scan(&existing); e != nil {
			return e
		}
		if string(existing) != string(p.payload) {
			return errors.New("immutable report conflict")
		}
		if _, e = c.db.ExecContext(ctx, "DELETE FROM outbox WHERE start=?", p.start); e != nil {
			return e
		}
	}
	return nil
}
func (c *Collector) initialise(ctx context.Context) error {
	var watermark int64
	if e := c.db.QueryRowContext(ctx, "SELECT watermark FROM control WHERE id=1").Scan(&watermark); e != nil {
		return e
	}
	if watermark == 0 {
		start, end := window(c.now(), c.cfg.Period)
		first := start
		if c.now().After(start) {
			first = end
		}
		_, e := c.db.ExecContext(ctx, "UPDATE control SET watermark=? WHERE id=1", first.Unix())
		return e
	}
	return nil
}
func (c *Collector) Tick(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.initialise(ctx); e != nil {
		return e
	}
	var a active
	e := c.load(ctx, &a)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	if e == nil && c.now().Unix() >= a.End {
		if e = c.finalise(ctx, a); e != nil {
			return e
		}
		a = active{}
	}
	if e = c.cleanKeys(a.Start); e != nil {
		return e
	}
	return c.publish(ctx)
}

// Discard disables collection without stranding personal records until a future
// restart. Already-approved outbox rows survive; incomplete reports are lost.
func (c *Collector) Discard(ctx context.Context) (err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer func() { err = errors.Join(err, c.cleanKeys(0)) }()
	tx, e := c.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for _, q := range []string{"UPDATE control SET watermark=MAX(watermark,COALESCE((SELECT end FROM active WHERE id=1),0)) WHERE id=1", "DELETE FROM observations", "DELETE FROM active"} {
		if _, e = tx.ExecContext(ctx, q); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (c *Collector) Run(ctx context.Context, log *slog.Logger) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	sweep := func() {
		if e := c.Tick(ctx); e != nil && ctx.Err() == nil {
			log.Error("device_analytics_housekeeping_failed")
		}
	}
	sweep()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweep()
		case job := <-c.queue:
			attempt, cancel := context.WithTimeout(ctx, time.Second)
			e := c.observe(attempt, job.id, job.attrs, job.at)
			cancel()
			if e != nil && ctx.Err() == nil {
				log.Warn("device_analytics_collection_failed")
			}
		}
	}
}
