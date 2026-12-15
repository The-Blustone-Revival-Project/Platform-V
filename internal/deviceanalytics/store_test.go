// SPDX-License-Identifier: GPL-3.0-only
package deviceanalytics

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var start = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

const sample = `{"os_type":"Android","os_ver":"private-exact-version","device_model":"Samsung private-model","lang":"en","locale":"private-locale","resolution":"1080x1920","net_type":"WIFI","unused":"private-extra"}`

type fixture struct {
	c    *Collector
	dirs []string
	at   time.Time
}

func setup(t *testing.T, period string, minimum int) *fixture {
	t.Helper()
	base := t.TempDir()
	dirs := []string{filepath.Join(base, "collection"), filepath.Join(base, "keys"), filepath.Join(base, "reports")}
	c, e := Open(dirs[0], dirs[1], dirs[2], Config{period, minimum})
	if e != nil {
		t.Fatal(e)
	}
	f := &fixture{c: c, dirs: dirs, at: start}
	c.Now = func() time.Time { return f.at }
	t.Cleanup(func() { f.c.Close() })
	if e = c.Tick(context.Background()); e != nil {
		t.Fatal(e)
	}
	return f
}
func (f *fixture) observe(t *testing.T, id string) {
	t.Helper()
	if e := f.c.Observe(context.Background(), id, sample); e != nil {
		t.Fatal(e)
	}
}
func (f *fixture) tick(t *testing.T) {
	t.Helper()
	if e := f.c.Tick(context.Background()); e != nil {
		t.Fatal(e)
	}
}
func (f *fixture) rows(t *testing.T) []Row {
	t.Helper()
	r, e := OpenReporter(filepath.Join(f.dirs[2], "reports.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/reports", nil))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var rows []Row
	if e = json.Unmarshal(w.Body.Bytes(), &rows); e != nil {
		t.Fatal(e)
	}
	return rows
}
func count(t *testing.T, c *Collector, table string) int {
	t.Helper()
	var n int
	if e := c.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); e != nil {
		t.Fatal(e)
	}
	return n
}

func TestDedupEncryptionWindowAndErasure(t *testing.T) {
	f := setup(t, "month", 2)
	f.observe(t, "private-device-one")
	f.observe(t, "private-device-one")
	f.observe(t, "private-device-two")
	if count(t, f.c, "observations") != 2 {
		t.Fatal("repeat login counted twice")
	}
	if rows := f.rows(t); len(rows) != 0 {
		t.Fatal("partial-period report leaked")
	}
	b, e := os.ReadFile(filepath.Join(f.dirs[0], "collection.db"))
	if e != nil {
		t.Fatal(e)
	}
	for _, secret := range []string{"private-device-one", "private-model", "private-locale", "private-extra", "private-exact-version", "samsung", "1080_or_more"} {
		if bytes.Contains(b, []byte(secret)) {
			t.Fatalf("plaintext stored: %s", secret)
		}
	}
	f.at = time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	f.tick(t)
	rows := f.rows(t)
	if len(rows) != 5 {
		t.Fatalf("want five released marginals, got %v", rows)
	}
	for _, r := range rows {
		if r.Count != 2 || !r.PeriodStart.Equal(start) || !r.PeriodEnd.Equal(f.at) {
			t.Fatal(r)
		}
	}
	if count(t, f.c, "observations") != 0 || count(t, f.c, "active") != 0 || count(t, f.c, "outbox") != 0 {
		t.Fatal("raw data/outbox remained")
	}
	keys, _ := os.ReadDir(f.dirs[1])
	if len(keys) != 0 {
		t.Fatal("expired key remained")
	}
	f.tick(t)
	if len(f.rows(t)) != 5 {
		t.Fatal("duplicate report on retry")
	}
}
func TestSuppressionAndNoComplementDisclosure(t *testing.T) {
	a := active{start.Unix(), start.AddDate(0, 1, 0).Unix(), "month", 2}
	items := []attributes{{"os_family": "android", "language": "en"}, {"os_family": "android", "language": "en"}, {"os_family": "ios", "language": "en"}}
	rows := aggregate(a, items)
	if len(rows) != 1 || rows[0].Dimension != "language" || rows[0].Count != 3 {
		t.Fatal(rows)
	}
	if len(aggregate(a, items[:1])) != 0 {
		t.Fatal("minimum bypassed")
	}
	f := setup(t, "month", 20)
	f.observe(t, "one")
	f.at = start.AddDate(0, 1, 0)
	f.tick(t)
	if len(f.rows(t)) != 0 {
		t.Fatal("small cohort published")
	}
	if count(t, f.c, "observations") != 0 {
		t.Fatal("small cohort retained")
	}
}
func TestInitialPartialWindowAndCalendar(t *testing.T) {
	f := setup(t, "month", 2)
	// Reset the startup watermark to exercise a first launch mid-month.
	_, _ = f.c.db.Exec("UPDATE control SET watermark=0")
	f.at = start.AddDate(0, 0, 14)
	f.tick(t)
	f.observe(t, "one")
	if count(t, f.c, "observations") != 0 {
		t.Fatal("initial partial month collected")
	}
	f.at = start.AddDate(0, 1, 0)
	f.observe(t, "one")
	f.observe(t, "two")
	if len(f.rows(t)) != 0 {
		t.Fatal("early publish")
	}
	f.at = start.AddDate(0, 2, 0)
	f.tick(t)
	rows := f.rows(t)
	if len(rows) != 5 || rows[0].PeriodStart.Month() != time.February {
		t.Fatal(rows)
	}
	leap := time.Date(2028, 2, 15, 0, 0, 0, 0, time.UTC)
	a, b := window(leap, "month")
	if b.Sub(a) != 29*24*time.Hour {
		t.Fatal("month treated as duration")
	}
	a, b = window(start, "week")
	if a.Weekday() != time.Monday || b.Sub(a) != 7*24*time.Hour {
		t.Fatal("week boundary")
	}
	for _, p := range []string{"day", "week", "month", "quarter", "year"} {
		if e := (Config{p, 2}).Validate(); e != nil {
			t.Fatal(e)
		}
	}
	for _, cfg := range []Config{{"30d", 20}, {"month", 1}, {"month", 100001}} {
		if cfg.Validate() == nil {
			t.Fatal("unsafe config accepted")
		}
	}
}
func TestRestartRotationAndPolicySnapshot(t *testing.T) {
	f := setup(t, "month", 2)
	f.observe(t, "same-device")
	f.observe(t, "other-device")
	var before string
	_ = f.c.db.QueryRow("SELECT pseudonym FROM observations ORDER BY pseudonym LIMIT 1").Scan(&before)
	f.c.Close()
	c, e := Open(f.dirs[0], f.dirs[1], f.dirs[2], Config{"month", 20})
	if e != nil {
		t.Fatal(e)
	}
	f.c = c
	c.Now = func() time.Time { return f.at }
	f.at = start.AddDate(0, 1, 0)
	f.tick(t)
	if len(f.rows(t)) != 5 || f.rows(t)[0].Minimum != 2 {
		t.Fatal("active policy changed retroactively")
	}
	f.observe(t, "same-device")
	var after string
	_ = f.c.db.QueryRow("SELECT pseudonym FROM observations").Scan(&after)
	if before == after {
		t.Fatal("cross-period identifier stable")
	}
	f.at = start.AddDate(0, 2, 0)
	f.tick(t)
	if len(f.rows(t)) != 5 {
		t.Fatal("new minimum not applied")
	}
}
func TestPublicationFailureDoesNotExtendRawRetention(t *testing.T) {
	f := setup(t, "month", 2)
	f.observe(t, "one")
	f.observe(t, "two")
	f.c.reports.Close()
	f.at = start.AddDate(0, 1, 0)
	if f.c.Tick(context.Background()) == nil {
		t.Fatal("expected reporting failure")
	}
	if count(t, f.c, "observations") != 0 || count(t, f.c, "outbox") != 1 {
		t.Fatal("bad erasure/outbox state")
	}
	keys, _ := os.ReadDir(f.dirs[1])
	if len(keys) != 0 {
		t.Fatal("key retained")
	}
	db, e := openDB(filepath.Join(f.dirs[2], "reports.db"))
	if e != nil {
		t.Fatal(e)
	}
	f.c.reports = db
	f.tick(t)
	if len(f.rows(t)) != 5 || count(t, f.c, "outbox") != 0 {
		t.Fatal("publication retry failed")
	}
}
func TestCorruptPeriodAndDisableEraseData(t *testing.T) {
	f := setup(t, "month", 2)
	f.observe(t, "one")
	f.observe(t, "two")
	_, _ = f.c.db.Exec("UPDATE observations SET payload=x'00'")
	f.at = start.AddDate(0, 1, 0)
	if f.c.Tick(context.Background()) == nil {
		t.Fatal("corruption not signalled")
	}
	if count(t, f.c, "observations") != 0 {
		t.Fatal("corrupt expired records retained")
	}
	keys, _ := os.ReadDir(f.dirs[1])
	if len(keys) != 0 {
		t.Fatal("corrupt period key retained")
	}
	f.tick(t)
	if len(f.rows(t)) != 0 {
		t.Fatal("corrupt report released")
	}
	f.observe(t, "three")
	if e := f.c.Discard(context.Background()); e != nil {
		t.Fatal(e)
	}
	if count(t, f.c, "observations") != 0 || count(t, f.c, "active") != 0 {
		t.Fatal("disabled data retained")
	}
}
func TestRejectUnneededValuesAndReporterSurface(t *testing.T) {
	f := setup(t, "day", 2)
	for _, id := range []string{"", "unknown", "00000000-0000-0000-0000-000000000000", strings.Repeat("x", 257)} {
		f.observe(t, id)
	}
	if e := f.c.Observe(context.Background(), "one", `{"os_type":5}`); e != nil {
		t.Fatal(e)
	}
	if count(t, f.c, "observations") != 0 {
		t.Fatal("invalid observation retained")
	}
	r, e := OpenReporter(filepath.Join(f.dirs[2], "reports.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	for _, tc := range []struct {
		method, path string
		status       int
	}{{"GET", "/reports?device=one", 400}, {"POST", "/reports", 405}, {"GET", "/collection", 404}} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.status {
			t.Fatal(tc, w.Code)
		}
	}
	if _, e = r.db.Exec("DELETE FROM reports"); e == nil {
		t.Fatal("reporter has write access")
	}
}

func TestConcurrentObservationAndSweep(t *testing.T) {
	f := setup(t, "month", 2)
	f.observe(t, "one")
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = f.c.Observe(context.Background(), "one", sample)
			_ = f.c.Tick(context.Background())
		}()
	}
	wg.Wait()
	if count(t, f.c, "observations") != 1 {
		t.Fatal("concurrent duplicate counted")
	}
}

func TestScheduleChangeDoesNotOverlapPublishedPeriod(t *testing.T) {
	f := setup(t, "day", 2)
	f.observe(t, "one")
	f.observe(t, "two")
	f.at = start.AddDate(0, 0, 1)
	f.c.cfg = Config{"month", 2}
	f.tick(t)
	if len(f.rows(t)) != 5 {
		t.Fatal("old schedule not closed")
	}
	f.observe(t, "one")
	if count(t, f.c, "observations") != 0 {
		t.Fatal("overlapping monthly cohort created")
	}
	f.at = start.AddDate(0, 1, 0)
	f.observe(t, "one")
	if count(t, f.c, "observations") != 1 {
		t.Fatal("new non-overlapping window unavailable")
	}
}

func TestQueueIsBoundedAndIndependentOfDiskWork(t *testing.T) {
	f := setup(t, "month", 2)
	f.c.mu.Lock()
	for i := 0; i < 300; i++ {
		if e := f.c.Enqueue(context.Background(), "one", sample); e != nil {
			t.Fatal(e)
		}
	}
	if len(f.c.queue) != 256 {
		t.Fatal("queue was not bounded")
	}
	job := <-f.c.queue
	if strings.Contains(job.attrs["manufacturer"], "private") || len(job.attrs) != 5 {
		t.Fatal("unnormalized attributes queued")
	}
	f.c.queue <- job
	f.c.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.c.Run(ctx, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(3 * time.Second)
	for count(t, f.c, "observations") != 1 {
		if time.Now().After(deadline) {
			t.Fatal("worker did not collect queued observation")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestQueuedObservationCannotMoveIntoAnotherPeriod(t *testing.T) {
	f := setup(t, "month", 2)
	if e := f.c.observe(context.Background(), "late", attributes{"os_family": "android"}, start.Add(-time.Second)); e != nil {
		t.Fatal(e)
	}
	if count(t, f.c, "observations") != 0 {
		t.Fatal("stale observation entered new period")
	}
}

func TestKeyCleanupTouchesOnlyCollectorOwnedFiles(t *testing.T) {
	f := setup(t, "month", 2)
	other := filepath.Join(f.dirs[1], "unrelated.key")
	if e := os.WriteFile(other, []byte("not-an-analytics-key"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := f.c.Discard(context.Background()); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(other); e != nil {
		t.Fatal("cleanup removed unrelated file")
	}
}
