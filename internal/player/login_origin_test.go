// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestSplitOriginGuestLinkReturnsOnlyToOriginalBrowser(t *testing.T) {
	h, guest, cookie, csrf := browserGuest(t)
	h.Service.LoginURL = "https://login.accounts.example"
	prepared := browserRequest(h, "POST", "/web-api/link", map[string]any{}, cookie, csrf, h.Service.PublicURL)
	var handoff struct {
		URL string `json:"authorize_url"`
	}
	if prepared.Code != 200 || json.Unmarshal(prepared.Body.Bytes(), &handoff) != nil || !strings.HasPrefix(handoff.URL, h.Service.LoginURL+"/oauth/discord/start?") {
		t.Fatal(prepared.Code, prepared.Body.String())
	}
	start := httptest.NewRecorder()
	h.ServeHTTP(start, httptest.NewRequest("GET", handoff.URL, nil))
	provider, _ := url.Parse(start.Header().Get("Location"))
	callback := httptest.NewRequest("GET", h.Service.LoginURL+"/oauth/discord/callback?code=valid&state="+provider.Query().Get("state"), nil)
	callback.AddCookie(start.Result().Cookies()[0])
	finished := httptest.NewRecorder()
	h.ServeHTTP(finished, callback)
	address := finished.Header().Get("Location")
	if finished.Code != 303 || !strings.HasPrefix(address, h.Service.PublicURL+"/web/return?ticket=") || strings.Contains(address, guest.VSToken) {
		t.Fatal(finished.Code, address)
	}
	for _, c := range finished.Result().Cookies() {
		if c.Name == browserCookie {
			t.Fatal("parent-domain session set by login callback")
		}
	}
	// A stolen return URL cannot establish a session in another browser.
	wrong := httptest.NewRequest("GET", address, nil)
	wrong.AddCookie(&http.Cookie{Name: browserCookie, Value: strings.Repeat("x", 43)})
	denied := httptest.NewRecorder()
	h.ServeHTTP(denied, wrong)
	if len(denied.Result().Cookies()) != 0 {
		t.Fatal("unbound browser accepted")
	}
	right := httptest.NewRequest("GET", address, nil)
	right.AddCookie(cookie)
	returned := httptest.NewRecorder()
	h.ServeHTTP(returned, right)
	if returned.Code != 303 || returned.Header().Get("Location") != "/en/complete.html#linked" {
		t.Fatal(returned.Code, returned.Body.String())
	}
	cookies := returned.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != browserCookie || cookies[0].Domain != "" || !cookies[0].Secure || !cookies[0].HttpOnly {
		t.Fatal("unsafe account cookie", cookies)
	}
	replay := httptest.NewRecorder()
	h.ServeHTTP(replay, right)
	if len(replay.Result().Cookies()) != 0 {
		t.Fatal("return capability replayed")
	}
	me := browserRequest(h, "GET", "/web-api/me", nil, cookies[0], "", h.Service.PublicURL)
	var summary struct {
		PVID   uint32 `json:"pvid"`
		CSRF   string `json:"csrf_token"`
		Linked bool   `json:"discord_linked"`
	}
	if me.Code != 200 || json.Unmarshal(me.Body.Bytes(), &summary) != nil || summary.PVID != guest.Account.PVID || !summary.Linked {
		t.Fatal("guest identity lost", me.Code, me.Body.String())
	}
	completed := browserRequest(h, "POST", "/web-api/complete", map[string]any{}, cookies[0], summary.CSRF, h.Service.PublicURL)
	if completed.Code != 200 || !strings.Contains(completed.Body.String(), `"action_type":7`) || strings.Contains(completed.Body.String(), "vs_token") {
		t.Fatal("native link completion lost", completed.Code, completed.Body.String())
	}
	// Even a copied cookie cannot be used on the other public origin.
	cross := httptest.NewRequest("GET", h.Service.LoginURL+"/web-api/me", nil)
	cross.AddCookie(cookies[0])
	blocked := httptest.NewRecorder()
	h.ServeHTTP(blocked, cross)
	if blocked.Code != 401 {
		t.Fatal("account cookie accepted on login origin", blocked.Code)
	}
}

func TestSplitOriginStandaloneLoginKeepsHostOnlySession(t *testing.T) {
	s := fixture(t)
	s.LoginURL = "https://login.accounts.example"
	h := Public{Service: s, Discord: &fakeDiscord{}}
	start := httptest.NewRecorder()
	h.ServeHTTP(start, httptest.NewRequest("GET", s.LoginURL+"/oauth/discord/start?lang=ja", nil))
	u, _ := url.Parse(start.Header().Get("Location"))
	r := httptest.NewRequest("GET", s.LoginURL+"/oauth/discord/callback?code=valid&state="+u.Query().Get("state"), nil)
	r.AddCookie(start.Result().Cookies()[0])
	finished := httptest.NewRecorder()
	h.ServeHTTP(finished, r)
	if finished.Code != 303 || finished.Header().Get("Location") != "/ja/complete.html" {
		t.Fatal(finished.Code, finished.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range finished.Result().Cookies() {
		if c.Name == browserCookie {
			cookie = c
		}
	}
	if cookie == nil || cookie.Domain != "" {
		t.Fatal("missing host-only cookie")
	}
	read := httptest.NewRequest("GET", s.LoginURL+"/web-api/me", nil)
	read.AddCookie(cookie)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, read)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if browserRequest(h, "GET", "/web-api/me", nil, cookie, "", s.PublicURL).Code != 401 {
		t.Fatal("login session accepted on account origin")
	}
}
