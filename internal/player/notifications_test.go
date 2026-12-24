// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/registry"

	"context"
	"database/sql"

	"errors"
	"net/http/httptest"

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
func TestNotificationOutboxReplayAndExpiry(t *testing.T) {
	s := fixture(t)
	now := noticeClock(s)
	ctx := context.Background()
	who := link(t, s, "2001")
	noticePrefs(t, s, "2001", NotificationPreferences{Account: true})
	noticeFreeze(t, s, who.PVID)
	first, e := s.nextNotices(ctx, 1)
	if e != nil || len(first) != 1 {
		t.Fatal(e)
	}
	replay, e := s.nextNotices(ctx, 1)
	if e != nil || len(replay) != 1 || replay[0].ID != first[0].ID {
		t.Fatal("lost stable publication key")
	}
	*now = first[0].Expires
	expired, e := s.nextNotices(ctx, 1)
	if e != nil || len(expired) != 0 {
		t.Fatal("expired notice republished")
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
	items, e := s.nextNotices(ctx, 20)
	if e != nil || len(items) != 0 {
		t.Fatal("notice without opt in", e)
	}
	noticePrefs(t, s, "2001", NotificationPreferences{Entry: true, Reminders: true, Servers: []int32{4}})
	_ = s.NotifyEntryDenied(ctx, 4, who.PVID, "wrong")
	items, e = s.nextNotices(ctx, 20)
	if e != nil || len(items) != 0 {
		t.Fatal("invalid credentials caused notice", e)
	}
	for i := 0; i < 3; i++ {
		if e = s.NotifyEntryDenied(ctx, 4, who.PVID, who.Token); e != nil {
			t.Fatal(e)
		}
	}
	items, e = s.nextNotices(ctx, 20)
	if e != nil || len(items) != 1 || items[0].Kind != "maintenance_entry_denied" {
		t.Fatal(len(items), e)
	}
	_ = s.markPublished(ctx, items[0].ID)
	*now = now.Add(6 * time.Minute)
	_ = s.NotifyEntryDenied(ctx, 4, who.PVID, who.Token)
	items, e = s.nextNotices(ctx, 20)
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
	items, e = s.nextNotices(ctx, 20)
	if e != nil || len(items) != 0 {
		t.Fatal("stale schedule delivered", e)
	}
	*now = now.Add(time.Minute)
	if e = s.NotificationsTick(ctx); e != nil {
		t.Fatal(e)
	}
	items, e = s.nextNotices(ctx, 20)
	if e != nil || len(items) != 1 || items[0].Kind != "maintenance_reminder" {
		t.Fatal("new reminder missing", len(items), e)
	}
	noticePrefs(t, s, "2001", NotificationPreferences{})
	// A future lease may not ignore the now-disabled preference.
	*now = now.Add(31 * time.Second)
	items, e = s.nextNotices(ctx, 20)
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
	w = httptest.NewRecorder()
	routed.ServeHTTP(w, request)
	if w.Code != 404 {
		t.Fatal("legacy route active", w.Code)
	}
	request = trustedRequest("POST", "unused", `{"id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`, "2001")
	request.URL.Path = "/internal/natara/v1/notifications/authorize"
	w = httptest.NewRecorder()
	routed.ServeHTTP(w, request)
	if w.Code != 200 {
		t.Fatal("broker consent check unavailable", w.Code)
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
