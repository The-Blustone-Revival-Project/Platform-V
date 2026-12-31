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

func TestEventGrant(t *testing.T) {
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
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data struct {
			Pvid                uint32
			World, Total, Claim int
		}
		if json.NewDecoder(r.Body).Decode(&data) != nil || data.Pvid != guest.Account.PVID || data.World != 4 || data.Total != 18 || data.Claim != 5 || r.Header.Get("Authorization") != "Bearer test" || len(r.Cookies()) != 0 {
			t.Error("unexpected private request")
		}
		w.Write([]byte(`{"wins":5}`))
	}))
	defer backend.Close()
	old := http.DefaultTransport
	http.DefaultTransport = backend.Client().Transport
	defer func() { http.DefaultTransport = old }()
	s.Web.EventURL = backend.URL + "/internal/event"
	s.Web.EventKey = "test"
	s.Web.EventWorld = 4
	if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO world_records VALUES(?,4,1,'tester',?)", guest.Account.PVID, []byte(`{"lifetime":{"counts":{"club_attack_wins":18}}}`))
		return err
	}); e != nil {
		t.Fatal(e)
	}
	var cookie *http.Cookie
	call := func(path, csrf string, trusted bool) *httptest.ResponseRecorder {
		method := "GET"
		if strings.HasSuffix(path, "claim") {
			method = "POST"
		}
		r := httptest.NewRequest(method, s.PublicURL+path, strings.NewReader(`{"wins":5}`))
		r.Header.Set("X-Blustone-Web-Session", digest(raw))
		r.Header.Set("Origin", s.PublicURL)
		r.Header.Set("X-CSRF-Token", csrf)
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
	const launch = "/web/fight-club"
	const claim = "/web-api/fight-club/claim"
	if call(launch, "", false).Code != 403 || call(claim, "", true).Code != 401 {
		t.Fatal("missing adapter or cookie accepted")
	}
	w := call(launch, "", true)
	if w.Code != 303 {
		t.Fatal(w.Code)
	}
	cookie = w.Result().Cookies()[0]
	now = now.Add(11 * time.Minute)
	csrf := digest("fight-club-csrf/" + digest(raw))
	if call("/web-api/me", "", true).Code == 200 || call(claim, "", true).Code != 403 {
		t.Fatal("scope or CSRF")
	}
	if w = call(claim, csrf, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error { _, err := tx.Exec("DELETE FROM game_sessions"); return err }); e != nil {
		t.Fatal(e)
	}
	if call(claim, csrf, true).Code != 401 {
		t.Fatal("revoked")
	}
}
