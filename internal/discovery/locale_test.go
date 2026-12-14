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
	cfg := Config{PVURL: "https://pv.invalid", Country: "US", URLs: []URL{{Key: "maintenance", Address: "https://web.invalid/{locale}/maintenance.html"}, {Key: "email_login", Address: "https://web.invalid/{locale}/login.html", Parameters: "?app_code=%s&market=%d&lang=%s"}}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	h := Handler{AppCode: "_SR", Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Config: func() (Config, error) { return cfg, nil }, Catalog: func(context.Context, string) (registry.Catalog, error) {
		return registry.Catalog{Rows: []registry.CatalogRow{{ID: 1, State: 2}}}, nil
	}}
	for lang, want := range map[string]string{"en": "en", "ko": "ko", "ja": "ja", "zh": "zh-CN", "zh-hant": "zh-TW"} {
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
			if json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body.Data.URLs) != 2 {
				t.Fatal(w.Body.String())
			}
			if body.Data.URLs[0].Address != "https://web.invalid/"+want+"/maintenance.html" || body.Data.URLs[1].Address != "https://web.invalid/"+want+"/login.html" {
				t.Fatal(w.Body.String())
			}
		}
	}
	if !strings.Contains(cfg.URLs[0].Address, "{locale}") {
		t.Fatal("shared configuration mutated")
	}
}
