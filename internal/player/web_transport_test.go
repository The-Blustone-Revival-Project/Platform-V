// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWebGrantAgeAndIsolation(t *testing.T) {
	s := fixture(t)
	if e := s.ConfigureWeb(func(key string) string {
		if key == "WEB_TRANSPORT_ENABLED" {
			return "true"
		}
		return ""
	}); e != nil {
		t.Fatal(e)
	}
	now := s.now()
	s.Now = func() time.Time { return now }
	ctx := accounts.WithFamily(accounts.WithServerSelection(t.Context(), 9), [32]byte{1})
	guest, e := s.Accounts.Register(ctx, "_SR")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.WebToken(accounts.WithFamily(ctx, [32]byte{2}), guest.Account.PVID, guest.OTP); e == nil {
		t.Fatal("wrong family")
	}
	raw, e := s.WebToken(ctx, guest.Account.PVID, guest.OTP)
	if e != nil {
		t.Fatal(e)
	}
	h := Public{Service: s}
	var cookie *http.Cookie
	var data struct {
		CSRF     string `json:"csrf_token"`
		ReadOnly bool   `json:"read_only"`
	}
	call := func(path string, trusted bool) *httptest.ResponseRecorder {
		method := "GET"
		if path != "/web/account" && path != "/web-api/me" && !strings.Contains(path, "?") {
			method = "POST"
		}
		r := httptest.NewRequest(method, s.PublicURL+path, nil)
		r.Header.Set("Origin", s.PublicURL)
		r.Header.Set("X-Blustone-Web-Session", digest(raw))
		r.Header.Set("X-CSRF-Token", data.CSRF)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		if trusted {
			s.ForwardWeb(h, w, r)
		} else {
			h.ServeHTTP(w, r)
		}
		return w
	}
	if w := call("/web/account?web_token="+raw, false); len(w.Result().Cookies()) != 0 {
		t.Fatal("direct bypass")
	}
	open := func() {
		w := call("/web/account", true)
		if len(w.Result().Cookies()) != 1 {
			t.Fatal(w.Code, w.Header().Get("Location"))
		}
		cookie = w.Result().Cookies()[0]
		w = call("/web-api/me", true)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	open()
	if data.ReadOnly {
		t.Fatal("fresh")
	}
	if call("/web-api/me", false).Code != 401 {
		t.Fatal("untrusted headers")
	}
	now = now.Add(9 * time.Minute)
	open()
	now = now.Add(time.Minute)
	for _, path := range []string{"/web-api/delete", "/web-api/link", "/web-api/country", "/web-api/export"} {
		if w := call(path, true); w.Code != 403 || !strings.Contains(w.Body.String(), "fresh_login_required") {
			t.Fatal("write permission slid", path, w.Code)
		}
	}
	open()
	if !data.ReadOnly {
		t.Fatal("reopen elevated")
	}
	if call("/web-api/logout", true).Code != 200 || len(call("/web/account", true).Result().Cookies()) != 0 {
		t.Fatal("logout left cached launch active")
	}
	raw, e = s.WebToken(ctx, guest.Account.PVID, guest.OTP)
	if e != nil {
		t.Fatal(e)
	}
	open()
	newLogin, e := s.Accounts.Authenticate(ctx, "_SR", guest.Account.PVID, guest.VSToken)
	if e != nil {
		t.Fatal(e)
	}
	if call("/web-api/me", true).Code != 401 {
		t.Fatal("new login accepted old cookie")
	}
	s.Web.Lifetime = 30 * time.Minute
	raw, e = s.WebToken(ctx, guest.Account.PVID, newLogin.OTP)
	if e != nil {
		t.Fatal(e)
	}
	open()
	now = now.Add(s.Web.Lifetime)
	if len(call("/web/account", true).Result().Cookies()) != 0 {
		t.Fatal("expired")
	}
}

func TestDeletionGrace(t *testing.T) {
	s := fixture(t)
	s.DeletionGrace = 7 * 24 * time.Hour
	now := s.now()
	s.Now = func() time.Time { return now }
	ctx := t.Context()
	actor := "2002"
	v := link(t, s, actor)
	servers, e := s.Servers(ctx)
	if e != nil {
		t.Fatal(e)
	}
	schedule := func() Request {
		var r Request
		e := s.change(ctx, func(st *State, tx *sql.Tx) error {
			var e error
			r, e = s.DataRequest(ctx, tx, st, actor, "deletion", v.PVID, servers)
			return e
		})
		if e != nil || r.PVStatus != "scheduled" || r.DeleteAt == nil || len(r.Services) != 0 {
			t.Fatal(e, r.PVStatus)
		}
		return r
	}
	r := schedule()
	if s.completeDeletion(ctx, r.ID) == nil {
		t.Fatal("early execution")
	}
	if _, e = s.Linked(ctx, actor); e != nil {
		t.Fatal(e)
	}
	notices, e := s.nextNotices(ctx, 3)
	if e != nil || len(notices) != 1 || notices[0].Kind != "account_deletion_scheduled" {
		t.Fatal(e, len(notices))
	}
	cancel := func(actor string) error {
		return s.change(ctx, func(st *State, tx *sql.Tx) error { return s.cancelDeletion(ctx, tx, st, actor, "") })
	}
	if cancel("2003") == nil || cancel(actor) != nil || cancel(actor) == nil {
		t.Fatal("wrong cancellation result")
	}
	next := schedule()
	now = *next.DeleteAt
	if e = s.completeDeletion(ctx, r.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Linked(ctx, actor); e != nil || cancel(actor) == nil {
		t.Fatal("deadline or stale job")
	}
	for range 2 {
		if e = s.completeDeletion(ctx, next.ID); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = s.Linked(ctx, actor); e == nil {
		t.Fatal("still linked")
	}
}

func TestGuestRecovery(t *testing.T) {
	s := fixture(t)
	s.DeletionGrace = time.Hour
	ctx := accounts.WithServerSelection(t.Context(), 9)
	g, e := s.Accounts.Register(ctx, "_SR")
	if e != nil {
		t.Fatal(e)
	}
	r, e := s.unregister(ctx, g.Account.PVID, g.OTP)
	if e != nil || len(r.CancelCode) != 43 {
		t.Fatal(e)
	}
	if _, e = s.WebToken(ctx, g.Account.PVID, g.OTP); e == nil {
		t.Fatal("old otp valid")
	}
	cancel := func(code string) int {
		req := httptest.NewRequest("POST", s.PublicURL+"/web-api/cancel-deletion", strings.NewReader(`{"code":"`+code+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", s.PublicURL)
		w := httptest.NewRecorder()
		Public{Service: s}.ServeHTTP(w, req)
		return w.Code
	}
	if cancel(strings.Repeat("x", 43)) != 410 || cancel(r.CancelCode) != 200 || cancel(r.CancelCode) != 410 {
		t.Fatal("single-use recovery")
	}
}

func TestGraceDoesNotLiftSuspension(t *testing.T) {
	s := fixture(t)
	now := s.now()
	s.Now = func() time.Time { return now }
	ctx := t.Context()
	s.DeletionGrace = time.Hour
	actor := "9001"
	v := link(t, s, actor)
	resume := now.Add(2 * time.Hour)
	freeze := func(enabled bool, until *time.Time) error {
		return s.change(ctx, func(st *State, tx *sql.Tx) error { return s.Freeze(ctx, tx, v.PVID, enabled, until) })
	}
	if err := freeze(true, &resume); err != nil {
		t.Fatal(err)
	}
	worlds, e := s.Servers(ctx)
	if e != nil {
		t.Fatal(e)
	}
	schedule := func() {
		if err := s.change(ctx, func(st *State, tx *sql.Tx) error {
			_, e := s.DataRequest(ctx, tx, st, actor, "deletion", v.PVID, worlds)
			return e
		}); err != nil {
			t.Fatal(err)
		}
	}
	schedule()
	if freeze(false, nil) == nil {
		t.Fatal("administrative unfreeze cancelled deletion")
	}
	if e = s.change(ctx, func(st *State, tx *sql.Tx) error { return s.cancelDeletion(ctx, tx, st, actor, "") }); e != nil {
		t.Fatal(e)
	}
	record, e := s.Store.Lookup(ctx, v.PVID)
	if e != nil || !record.Frozen || record.ResumeAt == nil || !record.ResumeAt.Equal(resume) {
		t.Fatal("prior suspension lost", e)
	}
	schedule()
	now = now.Add(time.Hour)
	if e = s.finishLocalDeletions(ctx); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Linked(ctx, actor); e == nil {
		t.Fatal("standalone account survived")
	}
}

func TestWebConfig(t *testing.T) {
	for k, v := range map[string]string{"WEB_TRANSPORT_ENABLED": "perhaps", "WEB_LOGIN_TTL": "1m", "WEB_ELEVATED_TTL": "72h", "WEB_BROWSER_TTL": "0s", "ACCOUNT_DELETION_GRACE": "-1h"} {
		s := Service{}
		if s.ConfigureWeb(func(key string) string {
			if k == key {
				return v
			}
			return ""
		}) == nil {
			t.Fatal(k)
		}
	}
}
