// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/registry"
	"blustone-platformv/internal/storage"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func noticePrefs(t *testing.T, s *Service, actor string, p NotificationPreferences) {
	t.Helper()
	if e := s.Store.Transaction(context.Background(), func(tx *sql.Tx) error { return s.setNotificationPreferences(context.Background(), tx, actor, p) }); e != nil {
		t.Fatal(e)
	}
}
func noticeFreeze(t *testing.T, s *Service, id uint32) {
	t.Helper()
	command(t, s, "1001", "freeze-notice", func(_ *State, tx *sql.Tx) (any, error) { return nil, s.Freeze(context.Background(), tx, id, true, nil) })
}
func noticeClock(s *Service) *time.Time {
	now := s.now()
	s.Now = func() time.Time { return now }
	s.Accounts.Now = s.Now
	return &now
}
func TestNotificationLeasesExpiryAndDurability(t *testing.T) {
	s := fixture(t)
	now := noticeClock(s)
	ctx := context.Background()
	who := link(t, s, "2001")
	noticePrefs(t, s, "2001", NotificationPreferences{Account: true})
	noticeFreeze(t, s, who.PVID)
	first, e := s.ClaimNotices(ctx, "worker-a", 20)
	if e != nil || len(first) != 1 {
		t.Fatal(len(first), e)
	}
	n := first[0]
	if n.Delivery != "dm" {
		t.Fatal("missing private delivery classification")
	}
	if n.Expires.Sub(n.Created) != 5*time.Minute || n.LeaseUntil.Sub(n.Created) != 30*time.Second {
		t.Fatal("wrong default timing")
	}
	// A failed administrative tx must not leave either a freeze or a queue event.
	other := link(t, s, "2002")
	noticePrefs(t, s, "2002", NotificationPreferences{Account: true})
	_ = s.change(ctx, func(_ *State, tx *sql.Tx) error {
		if e := s.Freeze(ctx, tx, other.PVID, true, nil); e != nil {
			return e
		}
		return errors.New("rollback")
	})
	if _, e = s.Accounts.Authenticate(ctx, "_SR", other.PVID, other.Token); e != nil {
		t.Fatal("freeze survived rollback", e)
	}
	// Reopen encrypted SQLite, preserving the live lease.
	var seq int
	var name, path string
	if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "PRAGMA database_list").Scan(&seq, &name, &path)
	}); e != nil {
		t.Fatal(e)
	}
	s.Store.Close()
	reopened, e := storage.Open(path, bytes.Repeat([]byte{7}, 32))
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	s.Store = reopened
	s.Accounts.Repo = reopened
	next, e := s.ClaimNotices(ctx, "worker-b", 20)
	if e != nil || len(next) != 0 {
		t.Fatal("live lease lost on restart", e)
	}
	*now = now.Add(31 * time.Second)
	next, e = s.ClaimNotices(ctx, "worker-b", 20)
	if e != nil || len(next) != 1 || next[0].ID != n.ID || next[0].LeaseToken == n.LeaseToken {
		t.Fatal("lease not recovered", e)
	}
	if e = s.AckNotice(ctx, "worker-a", n.ID, n.LeaseToken, "delivered", 0); !errors.Is(e, ErrNotificationConflict) {
		t.Fatal("stale acknowledgement accepted", e)
	}
	n = next[0]
	if e = s.AckNotice(ctx, "worker-b", n.ID, n.LeaseToken, "retry", 7*time.Second); e != nil {
		t.Fatal(e)
	}
	next, e = s.ClaimNotices(ctx, "worker-c", 20)
	if e != nil || len(next) != 0 {
		t.Fatal("backoff ignored", e)
	}
	*now = now.Add(7 * time.Second)
	next, e = s.ClaimNotices(ctx, "worker-c", 20)
	if e != nil || len(next) != 1 {
		t.Fatal("retry missing", e)
	}
	n = next[0]
	*now = n.Expires
	if e = s.AckNotice(ctx, "worker-c", n.ID, n.LeaseToken, "delivered", 0); !errors.Is(e, ErrNotificationExpired) {
		t.Fatal("late delivery accepted", e)
	}
	next, e = s.ClaimNotices(ctx, "worker-d", 20)
	if e != nil || len(next) != 0 {
		t.Fatal("expired event reclaimed", e)
	}
}
func TestNotificationCustomTTLConcurrentClaimAndAck(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	now := noticeClock(s)
	s.NotificationTTL = 10 * time.Second
	s.NotificationLease = time.Minute
	who := link(t, s, "2001")
	noticePrefs(t, s, "2001", NotificationPreferences{Account: true})
	noticeFreeze(t, s, who.PVID)
	var lock sync.Mutex
	var all []NoticeDelivery
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, e := s.ClaimNotices(ctx, "worker", 1)
			lock.Lock()
			defer lock.Unlock()
			if e != nil {
				t.Error(e)
			}
			all = append(all, v...)
		}()
	}
	wg.Wait()
	if len(all) != 1 || !all[0].LeaseUntil.Equal(all[0].Expires) || all[0].Expires.Sub(*now) != 10*time.Second {
		t.Fatal("concurrent claim or expiry cap", len(all))
	}
	n := all[0]
	if e := s.AckNotice(ctx, "other-worker", n.ID, n.LeaseToken, "delivered", 0); !errors.Is(e, ErrNotificationConflict) {
		t.Fatal(e)
	}
	if e := s.AckNotice(ctx, "worker", n.ID, n.LeaseToken, "delivered", 0); e != nil {
		t.Fatal(e)
	}
	if e := s.AckNotice(ctx, "worker", n.ID, n.LeaseToken, "delivered", 0); e != nil {
		t.Fatal("ack not idempotent", e)
	}
	again, e := s.ClaimNotices(ctx, "worker", 20)
	if e != nil || len(again) != 0 {
		t.Fatal("delivered event repeated", e)
	}
}
func notificationWorld(t *testing.T, s *Service, start *time.Time) {
	t.Helper()
	if e := s.Registry.Repo.System(context.Background(), func(st *registry.State) error {
		st.Servers[4] = registry.Server{ID: 4, Owner: "1001", Fields: registry.Fields{Languages: []string{"en"}, Localizations: map[string]registry.Text{"en": {Name: "Test world"}}}, MaintenanceStartsAt: start, Health: registry.Health{Status: "healthy"}}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
func TestNotificationConsentMaintenanceDedupAndSchedule(t *testing.T) {
	s := fixture(t)
	now := noticeClock(s)
	ctx := context.Background()
	who := link(t, s, "2001")
	start := now.Add(-time.Minute)
	notificationWorld(t, s, &start)
	if e := s.NotifyEntryDenied(ctx, 4, who.PVID, who.Token); e != nil {
		t.Fatal(e)
	}
	items, e := s.ClaimNotices(ctx, "w", 20)
	if e != nil || len(items) != 0 {
		t.Fatal("notice without opt in", e)
	}
	noticePrefs(t, s, "2001", NotificationPreferences{Entry: true, Reminders: true, Servers: []int32{4}})
	_ = s.NotifyEntryDenied(ctx, 4, who.PVID, "wrong")
	items, e = s.ClaimNotices(ctx, "w", 20)
	if e != nil || len(items) != 0 {
		t.Fatal("invalid credentials caused notice", e)
	}
	for i := 0; i < 3; i++ {
		if e = s.NotifyEntryDenied(ctx, 4, who.PVID, who.Token); e != nil {
			t.Fatal(e)
		}
	}
	items, e = s.ClaimNotices(ctx, "w", 20)
	if e != nil || len(items) != 1 || items[0].Kind != "maintenance_entry_denied" {
		t.Fatal(len(items), e)
	}
	_ = s.AckNotice(ctx, "w", items[0].ID, items[0].LeaseToken, "delivered", 0)
	*now = now.Add(6 * time.Minute)
	_ = s.NotifyEntryDenied(ctx, 4, who.PVID, who.Token)
	items, e = s.ClaimNotices(ctx, "w", 20)
	if e != nil || len(items) != 0 {
		t.Fatal("incident repeated after delivery TTL", e)
	}
	future := now.Add(2 * time.Hour)
	notificationWorld(t, s, &future)
	if e = s.NotificationsTick(ctx); e != nil {
		t.Fatal(e)
	}
	// Changing the schedule cancels old reminder payloads, even before expiry.
	changed := future.Add(time.Minute)
	notificationWorld(t, s, &changed)
	items, e = s.ClaimNotices(ctx, "w", 20)
	if e != nil || len(items) != 0 {
		t.Fatal("stale schedule delivered", e)
	}
	*now = now.Add(time.Minute)
	if e = s.NotificationsTick(ctx); e != nil {
		t.Fatal(e)
	}
	items, e = s.ClaimNotices(ctx, "w", 20)
	if e != nil || len(items) != 1 || items[0].Kind != "maintenance_reminder" {
		t.Fatal("new reminder missing", len(items), e)
	}
	noticePrefs(t, s, "2001", NotificationPreferences{})
	// A future lease may not ignore the now-disabled preference.
	*now = now.Add(31 * time.Second)
	items, e = s.ClaimNotices(ctx, "w", 20)
	if e != nil || len(items) != 0 {
		t.Fatal("opt out ignored", e)
	}
}
func TestNotificationAPIRequiresWorkerScope(t *testing.T) {
	s := fixture(t)
	who := link(t, s, "2001")
	noticePrefs(t, s, "2001", NotificationPreferences{Account: true})
	noticeFreeze(t, s, who.PVID)
	h := NotificationHandler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage"}}}
	routed := registry.Handler{Notifications: h}
	request := trustedRequest("POST", "unused", `{}`, "2001")
	request.URL.Path = "/internal/natara/v1/notifications/claim"
	request.Header.Del("X-Discord-User-ID")
	w := httptest.NewRecorder()
	routed.ServeHTTP(w, request)
	if w.Code != 403 {
		t.Fatal("manage granted worker access", w.Code)
	}
	h.Identities["spiffe://blustone.local/natara"] = []string{"notifications"}
	request = trustedRequest("POST", "unused", `{}`, "2001")
	request.URL.Path = "/internal/natara/v1/notifications/claim"
	request.Header.Del("X-Discord-User-ID")
	w = httptest.NewRecorder()
	routed.ServeHTTP(w, request)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var out struct {
		Data []NoticeDelivery `json:"data"`
	}
	if json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Data) != 1 {
		t.Fatal("bad claim")
	}
	for _, body := range []string{`{"limit":101}`, `{"limit":1,"limit":2}`, `null`, `{"unknown":true}`} {
		r := trustedRequest("POST", "unused", body, "2001")
		r.URL.Path = request.URL.Path
		ww := httptest.NewRecorder()
		routed.ServeHTTP(ww, r)
		if ww.Code != 400 {
			t.Fatal("invalid claim accepted", body, ww.Code)
		}
	}
	n := out.Data[0]
	body, _ := json.Marshal(map[string]any{"id": n.ID, "lease_token": n.LeaseToken, "outcome": "undeliverable"})
	r := trustedRequest("POST", "unused", string(body), "2001")
	r.URL.Path = "/internal/natara/v1/notifications/ack"
	w = httptest.NewRecorder()
	routed.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), n.LeaseToken) {
		t.Fatal("lease leaked in acknowledgement")
	}
}
func TestNotificationPrivacyErasure(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	who := link(t, s, "2001")
	noticePrefs(t, s, "2001", NotificationPreferences{Account: true})
	noticeFreeze(t, s, who.PVID)
	if e := s.Store.Transaction(ctx, func(tx *sql.Tx) error { return s.eraseNotices(ctx, tx, "2001") }); e != nil {
		t.Fatal(e)
	}
	if e := s.noticeChange(ctx, func(st *noticeState, _ *sql.Tx) error {
		if len(st.Events) != 0 || len(st.Preferences) != 0 || len(st.Seen) != 0 {
			t.Fatal("personal queue data survived erasure")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	// Repository verifier is intentionally reusable for denial notices, but does
	// not issue an OTP or treat a frozen credential as gameplay authorization.
	if _, e := s.Accounts.VerifyCredential(ctx, "_SR", who.PVID, who.Token); e != nil {
		t.Fatal(e)
	}
	if e := s.Accounts.ValidateOTP(ctx, "_SR", who.PVID, "PV-FROZEN-NO-OTP"); !errors.Is(e, accounts.ErrFrozen) {
		t.Fatal(e)
	}
}
