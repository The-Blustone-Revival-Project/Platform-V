// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/webpages"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestBrowserLocaleSurvivesOAuthAndExport(t *testing.T) {
	for _, lang := range []string{"en", "ko", "ja", "zh", "zh-hant"} {
		t.Run(lang, func(t *testing.T) {
			h, _, cookie, csrf := browserGuestLocale(t, lang)
			s := h.Service
			locale := webpages.Locale(lang)
			exported := browserRequest(h, "POST", "/web-api/export", map[string]any{}, cookie, csrf, s.PublicURL)
			if exported.Code != 200 || !strings.Contains(exported.Body.String(), "/"+locale+"/export.html#") {
				t.Fatal(exported.Body.String())
			}
			prepared := browserRequest(h, "POST", "/web-api/link", map[string]any{}, cookie, csrf, s.PublicURL)
			var link struct {
				URL string `json:"authorize_url"`
			}
			_ = json.Unmarshal(prepared.Body.Bytes(), &link)
			start := httptest.NewRecorder()
			h.ServeHTTP(start, httptest.NewRequest("GET", s.PublicURL+link.URL, nil))
			u, _ := url.Parse(start.Header().Get("Location"))
			r := httptest.NewRequest("GET", s.PublicURL+"/oauth/discord/callback?code=valid&state="+u.Query().Get("state"), nil)
			r.AddCookie(start.Result().Cookies()[0])
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 303 || w.Header().Get("Location") != "/"+locale+"/complete.html#linked" {
				t.Fatal(w.Code, w.Header().Get("Location"))
			}
		})
	}
}

func TestStaticPageLanguageSwitchDoesNotChangeIdentity(t *testing.T) {
	h, guest, cookie, csrf := browserGuest(t)
	r := httptest.NewRequest("GET", h.Service.PublicURL+"/web-api/me", nil)
	r.AddCookie(cookie)
	r.Header.Set("X-Page-Language", "zh-TW")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var data struct {
		PVID uint32 `json:"pvid"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &data)
	if w.Code != 200 || data.PVID != guest.Account.PVID {
		t.Fatal(w.Code, w.Body.String())
	}
	exported := browserRequest(h, "POST", "/web-api/export", map[string]any{}, cookie, csrf, h.Service.PublicURL)
	if !strings.Contains(exported.Body.String(), "/zh-TW/export.html#") {
		t.Fatal(exported.Body.String())
	}
}
