// SPDX-License-Identifier: GPL-3.0-only
package discovery

import (
	"blustone-platformv/internal/registry"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestPrivatePageLinksUseDiscoveryConfiguration(t *testing.T) {
	cfg, err := Load("../../config/discovery.json")
	if err != nil {
		t.Fatal(err)
	}
	configError := false
	h := registry.Handler{Identities: registry.Identities{
		"spiffe://blustone.local/natara":  {"manage"},
		"spiffe://blustone.local/catalog": {"catalog"},
	}, Links: LinkHandler{Config: func() (Config, error) {
		if configError {
			return Config{}, errors.New("unreadable configuration")
		}
		return cfg, nil
	}}}
	call := func(method, page, query, identity string, verified bool) *httptest.ResponseRecorder {
		t.Helper()
		path := "/internal/natara/v1/policies/" + page
		if page == "login" {
			path = "/internal/natara/v1/account/login-url"
		}
		r := httptest.NewRequest(method, path+query, nil)
		if identity != "" {
			u, _ := url.Parse("spiffe://blustone.local/" + identity)
			leaf := &x509.Certificate{URIs: []*url.URL{u}}
			r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}
			if verified {
				r.TLS.VerifiedChains = [][]*x509.Certificate{{leaf}}
			}
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, page := range []string{"terms", "privacy", "login"} {
		for language, locale := range map[string]string{"": "en", "en": "en", "ko": "ko", "ja": "ja", "zh": "zh-CN", "zh-hant": "zh-TW", "zh-CN": "zh-CN", "unknown": "en"} {
			for _, identity := range []string{"natara", "catalog"} {
				for _, maintenance := range []bool{false, true} {
					cfg.Maintenance = maintenance
					w := call("GET", page, "?language="+language, identity, true)
					wantURL := "https://accounts.example.invalid/policies/" + locale + "/" + page + ".html"
					if page == "login" {
						wantURL = "https://accounts.example.invalid/" + locale + "/login.html"
					}
					var response struct {
						Data struct{ URL, Language string }
					}
					if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Data.Language != locale || response.Data.URL != wantURL || w.Header().Get("Cache-Control") != "no-store" {
						t.Fatal(page, language, identity, maintenance, w.Code, w.Body.String())
					}
				}
			}
		}
	}
	for _, page := range []string{"terms", "privacy", "login"} {
		for _, identity := range []string{"", "adapter"} {
			if w := call("GET", page, "", identity, true); w.Code != 403 {
				t.Fatal("unauthorized service accepted", w.Code)
			}
		}
		if w := call("GET", page, "", "natara", false); w.Code != 403 {
			t.Fatal("unverified chain accepted", w.Code)
		}
		if w := call("POST", page, "", "natara", true); w.Code != 405 || w.Header().Get("Allow") != "GET" {
			t.Fatal("non-GET accepted", w.Code)
		}
		for _, query := range []string{"?language=en&language=ko", "?pvid=123", "?language=%zz", "?language=abcdefghijklmnopqrstuvwxyz123456789"} {
			if w := call("GET", page, query, "natara", true); w.Code != 400 {
				t.Fatal("invalid query accepted", query, w.Code)
			}
		}
	}
	// Each request reads current settings; no duplicated URL defaults or cache.
	for i := range cfg.URLs {
		if cfg.URLs[i].Key == "rules_service" {
			cfg.URLs[i].Address = "https://operator.example/terms"
		}
		if cfg.URLs[i].Key == "email_login" {
			cfg.URLs[i].Address = "https://operator.example/sign-in"
		}
	}
	w := call("GET", "terms", "?language=ko", "natara", true)
	var updated struct{ Data struct{ URL string } }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &updated) != nil || updated.Data.URL != "https://operator.example/terms" {
		t.Fatal("custom policy URL not reloaded", w.Body.String())
	}
	w = call("GET", "login", "?language=ja", "natara", true)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &updated) != nil || updated.Data.URL != "https://operator.example/sign-in" {
		t.Fatal("login URL not reloaded", w.Code, w.Body.String())
	}
	configError = true
	if w := call("GET", "terms", "", "natara", true); w.Code != 503 {
		t.Fatal("configuration error ignored", w.Code)
	}
	if w := call("GET", "login", "", "natara", true); w.Code != 503 {
		t.Fatal("login configuration error ignored", w.Code)
	}
	configError = false
	for i := range cfg.URLs {
		if cfg.URLs[i].Key == "rules_privacy" {
			cfg.URLs[i].Parameters = "pvid={pvid}"
		}
	}
	if w := call("GET", "privacy", "", "natara", true); w.Code != 503 {
		t.Fatal("credential-formatted URL exposed", w.Code)
	}
	h.Links = LinkHandler{}
	if w := call("GET", "login", "", "natara", true); w.Code != 503 {
		t.Fatal("nil link config accepted", w.Code)
	}
	h.Links = LinkHandler{Config: func() (Config, error) { return cfg, nil }}
	cfg.URLs = []URL{{Key: "maintenance", Address: "https://operator.example/maintenance"}}
	if w := call("GET", "privacy", "", "natara", true); w.Code != 503 {
		t.Fatal("missing policy silently replaced", w.Code)
	}
	if w := call("GET", "login", "", "natara", true); w.Code != 503 || !strings.Contains(w.Body.String(), "login_url_unavailable") {
		t.Fatal("missing login silently replaced", w.Code, w.Body.String())
	}
}
