// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/httpapi"
	"blustone-platformv/internal/registry"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPreferredWorldLogin(t *testing.T) {
	s := fixture(t)
	now := noticeClock(s)
	ctx := context.Background()
	a := link(t, s, "3001")
	link(t, s, "3002")
	configureTestValidator(t, s, true)
	update := func(offline bool) {
		t.Helper()
		if err := s.Registry.Repo.System(ctx, func(st *registry.State) error {
			v := st.Servers[4]
			v.Languages = []string{"en"}
			v.Localizations = map[string]registry.Text{"en": {Name: "Four"}}
			v.Health.Status = "healthy"
			v.PublicURL = "http://four.example"
			v.ResourceVersion = 4
			if offline {
				v.Health.Status = "unhealthy"
			}
			st.Servers[4] = v
			v.ID = 7
			v.Health.Status = "healthy"
			v.PublicURL = "http://seven.example"
			v.ResourceVersion = 7
			v.Languages = []string{"ja"}
			v.Localizations = map[string]registry.Text{"ja": {Name: "Seven"}}
			st.Servers[7] = v
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	update(false)
	bot := Handler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage"}}}
	call := func(actor, body, key string, want int, expected string) {
		t.Helper()
		method := "PUT"
		if body == "" {
			method = "GET"
		}
		req := trustedRequest(method, "me/preferred-world", body, actor)
		req.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		bot.ServeHTTP(w, req)
		if w.Code != want || !strings.Contains(w.Body.String(), expected) {
			t.Fatalf("got %d %s", w.Code, w.Body.String())
		}
	}
	const set = `{"server_id":4}`
	const clear = `{"server_id":null}`
	call("3001", "", "", 200, clear)
	call("3003", set, "notlinked", 404, "not_linked")
	for _, invalid := range []string{`{}`, `{"server_id":-1}`, `{"server_id":0}`, `{"server_id":4,"pvid":1}`, `{"server_id":"4"}`} {
		call("3001", invalid, "invalid", 422, "invalid_world_preference")
	}
	call("3001", `{"server_id":123}`, "unknown", 409, "world_unavailable")
	call("3001", set, "first", 200, set)
	call("3002", "", "", 200, clear)
	calls := 0
	native := httpapi.Handler{Config: httpapi.Config{AppCode: "_SR"}, Service: s.Accounts, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		ColdWorld: func(ctx context.Context, id uint32, lang string) (int32, error) {
			calls++
			return s.ColdWorld(ctx, id, lang)
		},
		ServerLookup: func(ctx context.Context, id int32) (httpapi.Server, bool, error) {
			v, ok, e := s.Registry.Resolve(ctx, id)
			return httpapi.Server{ID: v.ID, PublicURL: v.PublicURL, ResourceVersion: v.ResourceVersion}, ok, e
		}}
	login := func(server, token string, code, want int) {
		t.Helper()
		*now = now.Add(time.Second)
		form := url.Values{"app_code": {"_SR"}, "app_ver": {"2.8.0.1"}, "platform": {"1"}, "pvid": {strconv.FormatUint(uint64(a.PVID), 10)}, "vs_token": {token}, "srv_id": {server}, "lang": {"ja"}}
		if server == "duplicate" {
			form["srv_id"] = []string{"0", "4"}
		}
		req := httptest.NewRequest("POST", "/v2/account/Login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		uri, _ := url.Parse("spiffe://test/transport")
		leaf := &x509.Certificate{URIs: []*url.URL{uri}}
		native.Config.TransportIdentities = []string{uri.String()}
		req.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
		req.Header.Set("X-Blustone-Session", strings.Repeat("ab", 32))
		native.ServeHTTP(w, req)
		var result struct {
			Code int `json:"result_code"`
			Data struct {
				ID      int `json:"srv_id"`
				Version int `json:"new_res_ver"`
			} `json:"ret_data"`
		}
		if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil || result.Code != code || result.Data.ID != want || result.Data.Version != want {
			t.Fatal(e, result)
		}
	}
	login("0", "bad-token", 2028, 0)
	login("duplicate", a.Token, 2, 0)
	login("123", a.Token, 3, 0)
	login("7", a.Token, 1, 7)
	if calls != 0 {
		t.Fatal("unverified, ambiguous or explicit choice used preference")
	}
	login("0", a.Token, 1, 4)
	update(true)
	login("0", a.Token, 3, 0)
	call("3001", set, "second", 409, "world_unavailable")
	login("7", a.Token, 1, 7)
	call("3001", "", "", 200, set)
	call("3001", clear, "clear", 200, clear)
	call("3001", set, "first", 200, set)
	call("3001", "", "", 200, clear)
	login("0", a.Token, 1, 7)
	b, _ := s.Linked(ctx, "3002")
	if id, e := s.ColdWorld(ctx, b.PVID, "ja"); e != nil || id != 7 {
		t.Fatal("missing default", id, e)
	}
}
