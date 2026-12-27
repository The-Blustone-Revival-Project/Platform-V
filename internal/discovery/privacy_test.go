// SPDX-License-Identifier: GPL-3.0-only
package discovery

import (
	"blustone-platformv/internal/observability"
	"blustone-platformv/internal/registry"
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Exercise the real discovery handler together with the process request logger.
// Only a validated, normalized resource revision may enter a discovery event.
func TestLauncherLogsOnlyNormalizedRevision(t *testing.T) {
	form := url.Values{
		"app_code": {"private-app-canary"}, "pv_ver": {"private-pv-canary"},
		"app_ver": {"private-version-canary"}, "res_ver": {"000987654321012345"},
		"dvc_md": {"private-model-canary"}, "lang": {"ja"},
		"locale": {"private-locale-canary"}, "os_type": {"private-os-canary"},
		"os_ver": {"private-os-version-canary"}, "net_type": {"private-network-canary"},
		"platform": {"1"}, "app_bundle_id": {"private-bundle-canary"},
		"resolution": {"private-resolution-canary"},
	}
	for _, query := range []string{"", "?device_id=private-query-canary"} {
		t.Run(query, func(t *testing.T) {
			var logs bytes.Buffer
			log, err := observability.Logger(&logs, "debug")
			if err != nil {
				t.Fatal(err)
			}
			h := Handler{AppCode: form.Get("app_code"), Log: log,
				Config: func() (Config, error) {
					return Config{PVURL: "https://pv.invalid", Country: "US", URLs: []URL{{Key: "maintenance", Address: "https://pv.invalid/status"}}}, nil
				},
				Catalog: func(context.Context, string) (registry.Catalog, error) {
					return registry.Catalog{Rows: []registry.CatalogRow{{ID: 1, State: 1}}}, nil
				},
			}
			r := httptest.NewRequest("POST", "/launcher/GetBaseInfo"+query, strings.NewReader(form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("User-Agent", "private-user-agent-canary")
			r.RemoteAddr = "192.0.2.123:4567"
			w := httptest.NewRecorder()
			observability.New(log).Wrap("backend", h).ServeHTTP(w, r)
			var reply struct {
				Code int `json:"result_code"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
				t.Fatal(err)
			}
			want := 1
			if query != "" {
				want = 2
			}
			if reply.Code != want {
				t.Fatalf("result=%d, want %d", reply.Code, want)
			}
			expected := 0
			if query == "" {
				expected = 1
			}
			if strings.Count(logs.String(), `"res_ver":"987654321012345"`) != expected || strings.Count(logs.String(), "987654321012345") != expected {
				t.Fatal("unexpected revision logging")
			}
			for field, values := range form {
				if field == "res_ver" && expected == 1 {
					continue
				}
				if strings.Contains(logs.String(), `"`+field+`"`) {
					t.Fatalf("form field logged: %s", field)
				}
				if strings.Contains(values[0], "canary") && strings.Contains(logs.String(), values[0]) {
					t.Fatalf("form value logged: %s", field)
				}
			}
			for _, secret := range []string{"private-query-canary", "private-user-agent-canary", "192.0.2.123", form.Get("res_ver")} {
				if strings.Contains(logs.String(), secret) {
					t.Fatal("private input entered logs")
				}
			}
			if !strings.Contains(logs.String(), `"msg":"http_request"`) {
				t.Fatal("request logging was not exercised")
			}
		})
	}
}
