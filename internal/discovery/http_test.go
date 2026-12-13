// SPDX-License-Identifier: GPL-3.0-only
package discovery

import (
	"blustone-platformv/internal/registry"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoveryEchoAndLiveState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "discovery.json")
	cfg := Config{PVURL: "https://pv.invalid", Country: "US", URLs: []URL{{Key: "maintenance", Address: "https://status.invalid/maintenance"}}}
	write := func() {
		b, _ := json.Marshal(cfg)
		if e := os.WriteFile(path, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	write()
	calls := 0
	currentState := 1
	currentLang := ""
	h := Handler{AppCode: "_SR", Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Config: func() (Config, error) { return Load(path) }, Catalog: func(_ context.Context, l string) (registry.Catalog, error) {
		calls++
		currentLang = l
		return registry.Catalog{Rows: []registry.CatalogRow{{ID: 30, State: currentState}}, Names: []registry.CatalogName{{ID: 30, Lang: l, Name: "World"}}, Options: []registry.Option{{Key: "recommend_server", Value: 30}}}, nil
	}}
	post := func(form string) map[string]json.RawMessage {
		r := httptest.NewRequest("POST", "/launcher/GetBaseInfo", strings.NewReader(form))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("HTTP contract")
		}
		var result map[string]json.RawMessage
		if json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatal("bad JSON")
		}
		return result
	}
	for _, version := range []string{"0", "1", "1634683", "9007199254740993", "18446744073709551615"} {
		out := post(url.Values{"app_code": {"_SR"}, "res_ver": {version}, "lang": {"ja"}}.Encode())
		var data map[string]json.RawMessage
		_ = json.Unmarshal(out["ret_data"], &data)
		if string(out["result_code"]) != "1" || string(data["res_ver"]) != version || currentLang != "ja" {
			t.Fatal("wrong echo or catalog")
		}
		if _, ok := data["new_res_ver"]; ok {
			t.Fatal("discovery leaked world resource requirement")
		}
	}
	currentState = 5
	out := post("app_code=_SR&res_ver=7")
	if !strings.Contains(string(out["ret_data"]), `"state":5`) {
		t.Fatal("stale catalog")
	}
	cfg.Maintenance = true
	write()
	before := calls
	out = post("app_code=_SR&res_ver=8")
	if string(out["result_code"]) != "1002" || calls != before || !strings.Contains(string(out["ret_data"]), `"res_ver":8`) {
		t.Fatal("maintenance reload or echo")
	}
	cfg.Maintenance = false
	write()
	for _, form := range []string{"app_code=_SR", "app_code=_SR&res_ver=-1", "app_code=_SR&res_ver=1.0", "app_code=_SR&res_ver=1e2", "app_code=_SR&res_ver=18446744073709551616", "app_code=_SR&res_ver=1&res_ver=2", "app_code=wrong&res_ver=1", "app_code=_SR&res_ver=1&lang=invalid"} {
		if string(post(form)["result_code"]) != "2" {
			t.Fatal("bad form accepted")
		}
	}
	if e := os.WriteFile(path, []byte(`{"unknown":true}`), 0600); e != nil {
		t.Fatal(e)
	}
	if string(post("app_code=_SR&res_ver=1")["result_code"]) != "14" {
		t.Fatal("bad live config accepted")
	}
	write()
	h.Catalog = func(context.Context, string) (registry.Catalog, error) {
		return registry.Catalog{}, errors.New("offline")
	}
	if string(post("app_code=_SR&res_ver=1")["result_code"]) != "14" {
		t.Fatal("catalog outage accepted")
	}
	h.Catalog = func(context.Context, string) (registry.Catalog, error) {
		return registry.Catalog{Rows: []registry.CatalogRow{}, Names: []registry.CatalogName{}, Options: []registry.Option{}}, nil
	}
	if string(post("app_code=_SR&res_ver=1")["result_code"]) != "1002" {
		t.Fatal("empty directory announced online")
	}
}
