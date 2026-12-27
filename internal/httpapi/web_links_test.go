// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/registry"
	"blustone-platformv/internal/storage"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestLoginWorldLinksResetAndSupportFallback(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "accounts.db"), bytes.Repeat([]byte{8}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	h := Handler{Service: accounts.Service{Repo: store}, WebOrigin: "https://pv.example", Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Config: Config{AppCode: "_SR", Servers: []Server{{ID: 1, PublicURL: "http://world-one.example", WebLinks: registry.WebLinks{"notice": "https://one.example/{locale}/news", "customer_service": "https://one.example/help"}}, {ID: 2, PublicURL: "http://world-two.example"}}}}
	h.Config.Servers[0].ChatURLs = registry.ChatURLs{"new_chat": "ws://one.example/social", "guild_chat": "ws://one.example/guild", "chat_whole": "ws://one.example/whole"}
	h.PVSupportURL = func(context.Context) (string, error) { return "https://pv.example/contact?language={locale}", nil }
	form := url.Values{"app_code": {"_SR"}, "app_ver": {"2.8.0.1"}, "market": {"1"}, "platform": {"1"}, "srv_id": {"1"}, "lang": {"zh-hant"}}
	post := func(path string) map[string]any {
		t.Helper()
		r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		authenticateAdapter(&h, r)
		h.ServeHTTP(w, r)
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["result_code"] != float64(1) {
			t.Fatal(w.Body.String(), err)
		}
		return body["ret_data"].(map[string]any)
	}
	links := func(data map[string]any) map[string]string {
		out := map[string]string{}
		for _, row := range data["url_list"].([]any) {
			v := row.(map[string]any)
			out[v["url_key"].(string)] = v["address"].(string)
		}
		return out
	}
	one := post("/v2/account/RegisterGuest")
	first := links(one)
	for k, v := range h.Config.Servers[0].ChatURLs {
		if first[k] != v {
			t.Fatal(first)
		}
	}
	if first["notice"] != "https://one.example/zh-TW/news" || first["customer_service"] != "https://one.example/help" {
		t.Fatal(first)
	}
	form.Set("pvid", strconv.FormatUint(uint64(one["pvid"].(float64)), 10))
	form.Set("vs_token", one["vs_token"].(string))
	form.Set("srv_id", "2")
	two := links(post("/v2/account/Login"))
	for _, key := range []string{"notice", "community", "tip", "help_desk", "new_chat", "guild_chat", "chat_whole"} {
		if value, ok := two[key]; !ok || value != "" {
			t.Fatal("stale world link", key, two)
		}
	}
	if two["customer_service"] != "https://pv.example/contact?language=zh-TW" {
		t.Fatal(two)
	}
	form.Set("srv_id", "1")
	back := links(post("/v2/account/Login"))
	for k, v := range h.Config.Servers[0].ChatURLs {
		if back[k] != v {
			t.Fatal(back)
		}
	}
	form.Set("srv_id", "2")
	h.PVSupportURL = nil
	three := links(post("/v2/account/Login"))
	if three["customer_service"] != "https://pv.example/zh-TW/support.html" {
		t.Fatal(three)
	}
}
