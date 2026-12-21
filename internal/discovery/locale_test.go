// SPDX-License-Identifier: GPL-3.0-only
package discovery

import (
	"blustone-platformv/internal/registry"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestDiscoveryLocalizedStaticURLs(t *testing.T) {
	// Exercise the shipped config too: native policy keys must point at the
	// actual per-language static paths, in normal and maintenance responses.
	cfg, err := Load("../../config/discovery.json")
	if err != nil {
		t.Fatal(err)
	}
	h := Handler{AppCode: "_SR", Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Config: func() (Config, error) { return cfg, nil }, Catalog: func(context.Context, string) (registry.Catalog, error) {
		return registry.Catalog{Rows: []registry.CatalogRow{{ID: 1, State: 2}}}, nil
	}}
	for lang, want := range map[string]string{"": "en", "en": "en", "ko": "ko", "ja": "ja", "zh": "zh-CN", "zh-hant": "zh-TW"} {
		for _, maintenance := range []bool{false, true} {
			cfg.Maintenance = maintenance
			r := httptest.NewRequest("POST", "/launcher/GetBaseInfo", strings.NewReader(url.Values{"app_code": {"_SR"}, "res_ver": {"7"}, "lang": {lang}}.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			var body struct {
				Data struct {
					URLs []URL `json:"url_list"`
				} `json:"ret_data"`
			}
			if json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body.Data.URLs) != len(cfg.URLs) {
				t.Fatal(w.Body.String())
			}
			urls := map[string]URL{}
			for _, u := range body.Data.URLs {
				urls[u.Key] = u
			}
			for key, suffix := range map[string]string{
				"maintenance":   "/" + want + "/maintenance.html",
				"email_login":   "/" + want + "/login.html",
				"rules_service": "/policies/" + want + "/terms.html",
				"rules_privacy": "/policies/" + want + "/privacy.html",
			} {
				if urls[key].Address != "https://accounts.example.invalid"+suffix {
					t.Fatalf("%s %s: %s", lang, key, w.Body.String())
				}
			}
			if urls["rules_service"].Parameters != "" || urls["rules_privacy"].Parameters != "" {
				t.Fatal("static policy pages must not receive account credentials or query formatting")
			}
		}
	}
	for _, u := range cfg.URLs {
		if (u.Key == "rules_service" || u.Key == "rules_privacy" || u.Key == "maintenance") && !strings.Contains(u.Address, "{locale}") {
			t.Fatal("shared configuration mutated")
		}
	}
}
