// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"

	"blustone-platformv/internal/webpages"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func browserGuest(t *testing.T) (Public, accounts.Login, *http.Cookie, string) {
	return browserGuestLocale(t, "en")
}
func browserGuestLocale(t *testing.T, locale string) (Public, accounts.Login, *http.Cookie, string) {
	t.Helper()
	s := fixture(t)
	h := Public{Service: s, Discord: &fakeDiscord{}}
	guest, err := s.Accounts.Register(accounts.WithServerSelection(context.Background(), 9), "_SR")
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.WebToken(context.Background(), guest.Account.PVID, guest.OTP)
	if err != nil {
		t.Fatal(err)
	}
	open := httptest.NewRecorder()
	h.ServeHTTP(open, httptest.NewRequest("GET", s.PublicURL+"/web/account?web_token="+ticket+"&lang="+url.QueryEscape(locale), nil))
	if open.Code != 303 || open.Header().Get("Location") != webpages.Page(locale, "account") {
		t.Fatal(open.Code, open.Body.String())
	}
	cookies := open.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != browserCookie || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].Path != "/" {
		t.Fatal("unsafe cookie", cookies)
	}
	replay := httptest.NewRecorder()
	h.ServeHTTP(replay, httptest.NewRequest("GET", s.PublicURL+"/web/account?web_token="+ticket, nil))
	if len(replay.Result().Cookies()) != 0 {
		t.Fatal("ticket reused")
	}
	me := browserRequest(h, "GET", "/web-api/me", nil, cookies[0], "", s.PublicURL)
	var data struct {
		CSRF string `json:"csrf_token"`
		PVID uint32 `json:"pvid"`
	}
	if json.Unmarshal(me.Body.Bytes(), &data) != nil || data.PVID != guest.Account.PVID || len(data.CSRF) != 43 {
		t.Fatal(me.Body.String())
	}
	return h, guest, cookies[0], data.CSRF
}
func browserRequest(h Public, method, path string, body any, cookie *http.Cookie, csrf, origin string) *httptest.ResponseRecorder {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, h.Service.PublicURL+path, strings.NewReader(string(raw)))
	r.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func TestBrowserOwnershipCSRFAndPVOnlyExport(t *testing.T) {
	h, guest, cookie, csrf := browserGuest(t)
	s := h.Service
	for _, v := range []struct {
		cookie       *http.Cookie
		csrf, origin string
		want         int
	}{{nil, csrf, s.PublicURL, 401}, {cookie, "", s.PublicURL, 403}, {cookie, csrf, "https://elsewhere.invalid", 403}} {
		w := browserRequest(h, "POST", "/web-api/export", map[string]any{}, v.cookie, v.csrf, v.origin)
		if w.Code != v.want {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	signer, pub := exportSigner(t)
	s.ExportSigner = signer
	w := browserRequest(h, "POST", "/web-api/export", map[string]any{}, cookie, csrf, s.PublicURL)
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Body.String())
	}
	var prepared struct {
		URL string `json:"download_url"`
	}
	if json.Unmarshal(w.Body.Bytes(), &prepared) != nil {
		t.Fatal(w.Body.String())
	}
	u, err := url.Parse(prepared.URL)
	if err != nil || len(u.Fragment) != 43 || u.RawQuery != "" {
		t.Fatal(prepared)
	}
	if err = s.change(context.Background(), func(st *State, _ *sql.Tx) error {
		if len(st.Requests) != 0 {
			t.Fatal("PV-only export queued a partner request")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Redemption is independent of the original browser, and exactly one wins.
	var wg sync.WaitGroup
	statuses := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := browserRequest(h, "POST", "/web-api/export/redeem", map[string]string{"ticket": u.Fragment}, nil, "", s.PublicURL)
			statuses <- r.Code
			if r.Code == 200 {
				if r.Header().Get("Content-Type") != "application/zip" {
					t.Error("wrong file type")
				}
				_, _, err := verifyDelivery(r.Body.Bytes(), pub, s.PublicURL)
				data := member(t, r.Body.Bytes(), "Platform/Account.json")
				if err != nil {
					t.Error(err)
					return
				}
				if !strings.Contains(string(data), `"game_data_included": false`) || strings.Contains(string(data), guest.VSToken) || strings.Contains(string(data), guest.OTP) {
					t.Error("incorrect export scope or credential leak")
				}
			}
		}()
	}
	wg.Wait()
	close(statuses)
	success, gone := 0, 0
	for status := range statuses {
		if status == 200 {
			success++
		}
		if status == 410 {
			gone++
		}
	}
	if success != 1 || gone != 1 {
		t.Fatal(success, gone)
	}
}

func TestBrowserDeleteConfirmationAndInvalidation(t *testing.T) {
	h, guest, cookie, csrf := browserGuest(t)
	s := h.Service
	bad := browserRequest(h, "POST", "/web-api/delete", map[string]any{"confirm_pvid": guest.Account.PVID + 1}, cookie, csrf, s.PublicURL)
	if bad.Code != 400 {
		t.Fatal(bad.Code)
	}
	prepared := browserRequest(h, "POST", "/web-api/export", map[string]any{}, cookie, csrf, s.PublicURL)
	var ticket struct {
		URL string `json:"download_url"`
	}
	_ = json.Unmarshal(prepared.Body.Bytes(), &ticket)
	good := browserRequest(h, "POST", "/web-api/delete", map[string]any{"confirm_pvid": guest.Account.PVID}, cookie, csrf, s.PublicURL)
	if good.Code != 200 {
		t.Fatal(good.Code, good.Body.String())
	}
	if browserRequest(h, "GET", "/web-api/me", nil, cookie, "", s.PublicURL).Code != 401 {
		t.Fatal("deleted account session usable")
	}
	u, _ := url.Parse(ticket.URL)
	if browserRequest(h, "POST", "/web-api/export/redeem", map[string]string{"ticket": u.Fragment}, nil, "", s.PublicURL).Code != 410 {
		t.Fatal("deleted export redeemable")
	}
}

func TestBrowserExpiryRevokeAndNativeLinkCompletion(t *testing.T) {
	h, _, cookie, csrf := browserGuest(t)
	s := h.Service
	prepared := browserRequest(h, "POST", "/web-api/link", map[string]any{}, cookie, csrf, s.PublicURL)
	var link struct {
		URL string `json:"authorize_url"`
	}
	_ = json.Unmarshal(prepared.Body.Bytes(), &link)
	start := httptest.NewRecorder()
	h.ServeHTTP(start, httptest.NewRequest("GET", s.PublicURL+link.URL, nil))
	u, _ := url.Parse(start.Header().Get("Location"))
	oauthCookie := start.Result().Cookies()[0]
	cb := httptest.NewRequest("GET", s.PublicURL+"/oauth/discord/callback?code=valid&state="+u.Query().Get("state"), nil)
	cb.AddCookie(oauthCookie)
	finished := httptest.NewRecorder()
	h.ServeHTTP(finished, cb)
	if finished.Code != 303 || finished.Header().Get("Location") != "/en/complete.html#linked" {
		t.Fatal(finished.Code, finished.Body.String())
	}
	if browserRequest(h, "GET", "/web-api/me", nil, cookie, "", s.PublicURL).Code != 401 {
		t.Fatal("initiating My Info cookie survived handoff")
	}
	var current *http.Cookie
	for _, c := range finished.Result().Cookies() {
		if c.Name == browserCookie {
			current = c
		}
	}
	me := browserRequest(h, "GET", "/web-api/me", nil, current, "", s.PublicURL)
	var data struct {
		CSRF string `json:"csrf_token"`
	}
	_ = json.Unmarshal(me.Body.Bytes(), &data)
	result := browserRequest(h, "POST", "/web-api/complete", map[string]any{}, current, data.CSRF, s.PublicURL)
	if result.Code != 200 || !strings.Contains(result.Body.String(), `"action_type":0`) || strings.Contains(result.Body.String(), "vs_token") {
		t.Fatal(result.Code, result.Body.String())
	}
	if browserRequest(h, "POST", "/web-api/complete", map[string]any{}, current, data.CSRF, s.PublicURL).Code != 410 {
		t.Fatal("completion replayed")
	}
	now := s.now().Add(browserLifetime)
	s.Now = func() time.Time { return now }
	if browserRequest(h, "GET", "/web-api/me", nil, current, "", s.PublicURL).Code != 401 {
		t.Fatal("expired session usable")
	}
}

func TestBrowserExportNeverFallsBackToUnsigned(t *testing.T) {
	h, _, cookie, csrf := browserGuest(t)
	h.Service.ExportSigner = nil
	reply := browserRequest(h, "POST", "/web-api/export", map[string]any{}, cookie, csrf, h.Service.PublicURL)
	if reply.Code != 503 {
		t.Fatal("browser export without signing key succeeded", reply.Code, reply.Body.String())
	}
	err := h.Service.change(context.Background(), func(_ *State, tx *sql.Tx) error {
		return browserDocument(context.Background(), h.Service, tx, func(b *browserState) error {
			if len(b.Exports) != 0 {
				t.Fatal("unsigned browser capability persisted")
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLegacyUnsignedBrowserTicketIsNotDelivered(t *testing.T) {
	h, _, cookie, csrf := browserGuest(t)
	prepared := browserRequest(h, "POST", "/web-api/export", map[string]any{}, cookie, csrf, h.Service.PublicURL)
	if prepared.Code != 200 {
		t.Fatal(prepared.Code, prepared.Body.String())
	}
	var result struct {
		URL string `json:"download_url"`
	}
	if err := json.Unmarshal(prepared.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(result.URL)
	if err != nil {
		t.Fatal(err)
	}
	err = h.Service.change(context.Background(), func(_ *State, tx *sql.Tx) error {
		return browserDocument(context.Background(), h.Service, tx, func(b *browserState) error {
			v := b.Exports[digest(u.Fragment)]
			v.Payload = json.RawMessage(`{"pvid":123,"private":"must not be sent"}`)
			b.Exports[digest(u.Fragment)] = v
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	reply := browserRequest(h, "POST", "/web-api/export/redeem", map[string]string{"ticket": u.Fragment}, nil, "", h.Service.PublicURL)
	if reply.Code != 410 || strings.Contains(reply.Body.String(), "must not be sent") {
		t.Fatal("unsigned legacy data delivered", reply.Code, reply.Body.String())
	}
}

func TestRetrieveCombinedExport(t *testing.T) {
	h, a, cookie, csrf := browserGuest(t)
	s := h.Service
	id := a.Account.PVID
	const actor = "2001"
	code := strings.Repeat("a", 43)
	s.ExportSigner, _ = exportSigner(t)
	now := s.now()
	snapshot, err := s.ExportSigner.Archive(s.PublicURL, code, now, now, json.RawMessage(`{"platform":{"nickname":"Demo"},"complete":true,"server_history_complete":true,"contributions":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.change(t.Context(), func(st *State, _ *sql.Tx) error {
		st.Links[actor] = Identity{PVID: id, DiscordID: actor}
		st.Requests[code] = Request{ID: code, PVID: id, Kind: "export", Owner: actor, CreatedAt: now, PVStatus: "completed", SignedExport: snapshot}
		if _, err := s.completedArchive(st, id+1, code); err == nil {
			t.Error("foreign player")
		}
		v := st.Requests[code]
		v.CreatedAt = now.Add(-24 * time.Hour)
		st.Requests["expired"] = v
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	prepare := func(code string) *httptest.ResponseRecorder {
		return browserRequest(h, "POST", "/web-api/export", map[string]string{"request_id": code}, cookie, csrf, s.PublicURL)
	}
	for _, bad := range []string{"unknown", "expired"} {
		if prepare(bad).Code != 410 {
			t.Fatal("invalid request accepted")
		}
	}
	w := prepare(code)
	var prepared struct {
		URL   string `json:"download_url"`
		Scope string
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &prepared) != nil || prepared.Scope != "combined" {
		t.Fatal(w.Code)
	}
	u, err := url.Parse(prepared.URL)
	if err != nil {
		t.Fatal(err)
	}
	redeem := func() *httptest.ResponseRecorder {
		return browserRequest(h, "POST", "/web-api/export/redeem", map[string]string{"ticket": u.Fragment}, nil, "", s.PublicURL)
	}
	download := redeem()
	if download.Code != 200 || download.Body.String() != string(archiveBytes(snapshot)) || redeem().Code != 410 {
		t.Fatal("wrong download or reused ticket")
	}
}

func TestBrowserCountry(t *testing.T) {
	h, _, cookie, csrf := browserGuest(t)
	origin := h.Service.PublicURL
	const path = "/web-api/country"
	sendChoice := func(body any) *httptest.ResponseRecorder {
		return browserRequest(h, "POST", path, body, cookie, csrf, origin)
	}
	first := map[string]any{"country_code": "JP", "expected_country_code": nil}
	me := browserRequest(h, "GET", "/web-api/me", nil, cookie, "", origin)
	var fields map[string]any
	if json.Unmarshal(me.Body.Bytes(), &fields) != nil || fields["country_code"] != nil || fields["country_changes_remaining"] != float64(1) || len(fields["supported_country_codes"].([]any)) != 246 {
		t.Fatal("initial flag")
	}
	for _, tc := range []struct {
		w    *httptest.ResponseRecorder
		want int
	}{
		{browserRequest(h, "POST", path, first, nil, csrf, origin), 401},
		{browserRequest(h, "POST", path, first, cookie, "", origin), 403},
		{browserRequest(h, "POST", path, first, cookie, csrf, "https://other.invalid"), 403},
		{browserRequest(h, "GET", path, nil, cookie, "", origin), 405},
		{sendChoice(map[string]any{"country_code": "JP"}), 400},
		{sendChoice(map[string]any{"country_code": "VS", "expected_country_code": nil}), 400},
		{sendChoice(map[string]any{"country_code": "CA", "expected_country_code": nil, "pvid": 3}), 400},
	} {
		if tc.w.Code != tc.want {
			t.Fatalf("want %d got %d %s", tc.want, tc.w.Code, tc.w.Body.String())
		}
	}
	// Two previews saw the neutral flag. The loser must not spend the remaining change.
	results := make(chan *httptest.ResponseRecorder, 2)
	for _, code := range []string{"JP", "CA"} {
		go func() { results <- sendChoice(map[string]any{"country_code": code, "expected_country_code": nil}) }()
	}
	a, b := <-results, <-results
	if a.Code != 200 {
		a, b = b, a
	}
	if a.Code != 200 || b.Code != 409 || !strings.Contains(b.Body.String(), "country_changed") || json.Unmarshal(a.Body.Bytes(), &fields) != nil || fields["country_changes_remaining"] != float64(1) {
		t.Fatal(a.Code, b.Code, a.Body.String(), b.Body.String())
	}
	code := fields["country_code"]
	if w := sendChoice(map[string]any{"country_code": code, "expected_country_code": code}); w.Code != 200 || !strings.Contains(w.Body.String(), `"country_changes_remaining":1`) {
		t.Fatal(w.Body.String())
	}
	if w := sendChoice(map[string]any{"country_code": "GB", "expected_country_code": code}); w.Code != 200 || !strings.Contains(w.Body.String(), `"country_changes_remaining":0`) {
		t.Fatal(w.Body.String())
	}
	if w := sendChoice(map[string]any{"country_code": "US", "expected_country_code": "GB"}); w.Code != 409 || !strings.Contains(w.Body.String(), "country_change_used") {
		t.Fatal(w.Body.String())
	}
}

func TestLinkedBrowserCountryOrigin(t *testing.T) {
	s := fixture(t)
	h := Public{Service: s}
	id := link(t, s, "3001").PVID
	s.LoginURL = "https://login.example"
	for _, origin := range []string{s.LoginURL, s.PublicURL} {
		w := httptest.NewRecorder()
		if err := h.newBrowserSession(w, httptest.NewRequest("GET", origin+"/", nil), id, nil, "en", ""); err != nil {
			t.Fatal(err)
		}
		cookie := w.Result().Cookies()[0]
		req := httptest.NewRequest("GET", origin+"/web-api/me", nil)
		req.AddCookie(cookie)
		me := httptest.NewRecorder()
		h.ServeHTTP(me, req)
		var data map[string]any
		if json.Unmarshal(me.Body.Bytes(), &data) != nil || data["discord_linked"] != true {
			t.Fatal(me.Code)
		}
		req = httptest.NewRequest("POST", origin+"/web-api/country", strings.NewReader(`{"country_code":"JP","expected_country_code":null}`))
		req.AddCookie(cookie)
		req.Header.Set("X-CSRF-Token", data["csrf_token"].(string))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		reply := httptest.NewRecorder()
		h.ServeHTTP(reply, req)
		want := 200
		if origin == s.LoginURL {
			want = 404
		}
		if reply.Code != want {
			t.Fatal(origin, reply.Code, reply.Body.String())
		}
	}
}
