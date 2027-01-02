// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fixture struct {
	t        *testing.T
	store    *SQLite
	service  *Service
	handler  Handler
	now      time.Time
	sequence int
}

func setup(t *testing.T) *fixture {
	t.Helper()
	store, e := Open(filepath.Join(t.TempDir(), "registry.db"), []string{"1001"})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { store.Close() })
	p, e := NewProbePolicy([]string{"health.example"}, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := &fixture{t: t, store: store, now: time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)}
	f.service = &Service{Repo: store, Probes: p, Now: func() time.Time { return f.now }}
	f.handler = Handler{Service: f.service, Identities: Identities{"spiffe://blustone.local/natara": {"manage", "catalog"}, "spiffe://blustone.local/discovery": {"catalog"}}, Log: slog.New(slog.NewJSONHandler(io.Discard, nil))}
	return f
}
func fields(version int, languages ...string) Fields {
	names := map[string]Text{}
	for _, l := range languages {
		names[l] = Text{fmt.Sprintf("World %d %s", version, l), "Synthetic world"}
	}
	return Fields{Languages: languages, Localizations: names, PublicURL: "https://game.example", ResourceVersion: uint64(version), ResourceDownloadURL: "https://resources.example/pack", HealthCheckURL: "https://health.example/readyz"}
}

func TestDisabledRetainsIdentityAndOwnershipHistory(t *testing.T) {
	f := setup(t)
	id := f.create("1001", fields(51, "en"))
	path := fmt.Sprintf("servers/%d", id)
	f.change("1001", "PUT", path+"/disabled", map[string]bool{"disabled": true})
	if !f.state().Servers[id].Disabled {
		t.Fatal("not disabled")
	}
	f.expect("1001", "GET", path, nil, 200)
	catalog, _, e := f.service.Catalog(context.Background(), "en")
	if e != nil || len(catalog.Rows) != 0 {
		t.Fatal(catalog, e)
	}
	f.change("1001", "PUT", path+"/disabled", map[string]bool{"disabled": false})
	v := f.state().Servers[id]
	if v.Disabled || v.ID != id || v.Health.Status != "unknown" {
		t.Fatal(v)
	}
	f.role("2001")
	f.change("1001", "PUT", path+"/owner", map[string]string{"discord_user_id": "2001"})
	v = f.state().Servers[id]
	if len(v.ContactHistory) != 2 || v.ContactHistory[0].DiscordID != "1001" {
		t.Fatal(v.ContactHistory)
	}
	var legacy Server
	if e = json.Unmarshal([]byte(`{"id":99,"deleted":true}`), &legacy); e != nil || !legacy.Disabled {
		t.Fatal("legacy tombstone lost", e)
	}
}
func (f *fixture) state() State {
	f.t.Helper()
	s, e := f.store.Read(context.Background())
	if e != nil {
		f.t.Fatal(e)
	}
	return s
}
func (f *fixture) call(actor, method, path string, value any, key string, revision uint64) *httptest.ResponseRecorder {
	f.t.Helper()
	var b []byte
	if v, ok := value.(string); ok {
		b = []byte(v)
	} else if value != nil {
		b, _ = json.Marshal(value)
	}
	r := httptest.NewRequest(method, "https://accounts/internal/natara/v1/"+path, bytes.NewReader(b))
	r.Header.Set("X-Discord-User-ID", actor)
	u, _ := url.Parse("spiffe://blustone.local/natara")
	leaf := &x509.Certificate{URIs: []*url.URL{u}}
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
	if method != "GET" {
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", key)
		if revision != 0 {
			r.Header.Set("If-Match", etag(revision))
		}
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}
func (f *fixture) change(actor, method, path string, value any) *httptest.ResponseRecorder {
	f.t.Helper()
	f.sequence++
	w := f.call(actor, method, path, value, fmt.Sprintf("test_%d", f.sequence), f.state().Revision)
	if w.Code != 200 {
		f.t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
	}
	return w
}
func (f *fixture) expect(actor, method, path string, value any, status int) {
	f.t.Helper()
	f.sequence++
	w := f.call(actor, method, path, value, fmt.Sprintf("test_%d", f.sequence), f.state().Revision)
	if w.Code != status {
		f.t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, status, w.Body.String())
	}
}
func (f *fixture) role(id string) {
	f.change("1001", "PUT", "principals/"+id, map[string]string{"role": ServerOwner})
}
func (f *fixture) create(actor string, v Fields) int32 {
	f.t.Helper()
	w := f.change(actor, "POST", "servers", v)
	var out struct {
		Data struct {
			Server Server `json:"server"`
		} `json:"data"`
	}
	if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil {
		f.t.Fatal(e)
	}
	return out.Data.Server.ID
}

func TestAuthorizationIdempotencyAndOwnership(t *testing.T) {
	f := setup(t)
	f.expect("2002", "POST", "servers", fields(1, "en"), 403)
	f.role("2002")
	f.role("3003")
	rev := f.state().Revision
	a := f.call("2002", "POST", "servers", fields(1, "en"), "discord_interaction_1", rev)
	if a.Code != 200 {
		t.Fatal(a.Body.String())
	}
	b := f.call("2002", "POST", "servers", fields(1, "en"), "discord_interaction_1", rev)
	if b.Code != 200 || b.Header().Get("Idempotency-Replayed") != "true" || a.Body.String() != b.Body.String() || len(f.state().Servers) != 1 {
		t.Fatal("retry created or changed server")
	}
	c := f.call("2002", "POST", "servers", fields(2, "en"), "discord_interaction_1", rev)
	if c.Code != 409 {
		t.Fatal("changed retry accepted")
	}
	c = f.call("2002", "POST", "servers", fields(2, "en"), "new_interaction", rev)
	if c.Code != 412 {
		t.Fatal("stale revision accepted")
	}
	f.expect("3003", "GET", "servers/1", nil, 403)
	f.expect("2002", "PUT", "servers/1/new", map[string]any{"enabled": true}, 403)
	f.expect("2002", "PUT", "servers/1/crowded", map[string]any{"enabled": true}, 403)
	f.expect("2002", "PUT", "principals/3003", map[string]string{"role": PVOwner}, 403)
	f.expect("1001", "PUT", "principals/1001", map[string]string{"role": "none"}, 409)
	f.expect("2002", "PUT", "servers/1/platform-manda", map[string]bool{"enabled": true}, 403)
	f.change("1001", "PUT", "servers/1/platform-manda", map[string]bool{"enabled": true})
	if !f.state().Servers[1].SupportsPlatformManda {
		t.Fatal("platform grant missing")
	}
	f.change("1001", "PUT", "servers/1/owner", map[string]string{"discord_user_id": "3003"})
	if f.state().Servers[1].SupportsPlatformManda {
		t.Fatal("new owner retained platform grant")
	}
	f.expect("2002", "PUT", "servers/1/maintenance", map[string]bool{"enabled": true}, 403)
	f.change("3003", "PUT", "servers/1/maintenance", map[string]bool{"enabled": true})
	f.change("1001", "PUT", "principals/3003", map[string]string{"role": "none"})
	f.expect("3003", "PUT", "servers/1/maintenance", map[string]bool{"enabled": false}, 403)
	if !f.state().Servers[1].MaintenanceActive(f.now) || f.state().Servers[1].New {
		t.Fatal("wrong default/status")
	}
	collision := fields(1, "en")
	collision.ResourceDownloadURL = "https://other-resources.example/pack"
	f.expect("2002", "POST", "servers", collision, 409)
	f.create("2002", fields(1, "en")) // worlds may share one published pack/version
}

func TestOrderingPreferencesAndNoDuplicateMultilingualWorlds(t *testing.T) {
	f := setup(t)
	f.create("1001", fields(1, "en", "ja"))
	f.create("1001", fields(2, "en"))
	f.create("1001", fields(3, "ja"))
	s := f.state().Settings
	one := int32(1)
	s.Fallback = &one
	s.LanguageOrder = []string{"ja", "en"}
	s.ServerOrder = map[string][]int32{"en": {2, 1}, "ja": {3, 1}}
	s.Preferred = map[string]int32{"en": 2, "ja": 3}
	f.change("1001", "PUT", "settings", s)
	for _, test := range []struct {
		lang      string
		ids       []int32
		preferred int32
	}{{"en", []int32{2, 1, 3}, 2}, {"ja", []int32{3, 1, 2}, 3}, {"fr", []int32{3, 1, 2}, 1}} {
		c, _, e := f.service.Catalog(context.Background(), test.lang)
		if e != nil {
			t.Fatal(e)
		}
		ids := []int32{}
		for _, row := range c.Rows {
			ids = append(ids, row.ID)
		}
		if !reflect.DeepEqual(ids, test.ids) || c.Recommended == nil || *c.Recommended != test.preferred {
			t.Fatal("wrong projection", test.lang, c)
		}
		for _, name := range c.Names {
			if name.Name == "" {
				t.Fatal("missing fallback name")
			}
		}
	}
	f.create("1001", fields(4, "ko"))
	c, _, e := f.service.Catalog(context.Background(), "ko")
	if e != nil || *c.Recommended != 4 {
		t.Fatal("single-language server not implicitly preferred", e)
	}
	f.expect("1001", "PUT", "servers/2/disabled", map[string]any{"disabled": true}, 409)
	f.expect("1001", "PATCH", "servers/3", map[string]any{"languages": []string{"en"}, "localizations": map[string]Text{"en": {"renamed", ""}}}, 409)
}

func TestHealthHysteresisNewExpiryAndPromotionPrecedence(t *testing.T) {
	f := setup(t)
	f.role("2002")
	id := f.create("2002", fields(1, "en"))
	ctx := context.Background()
	generation := f.state().Servers[id].Health.Generation
	revision := f.state().Revision
	check := func(good bool) {
		t.Helper()
		if e := f.service.HealthResult(ctx, id, generation, good, f.now); e != nil {
			t.Fatal(e)
		}
	}
	check(true)
	if f.state().Servers[id].ClientState(f.now) != 5 {
		t.Fatal("unknown admitted early")
	}
	check(true)
	if f.state().Servers[id].ClientState(f.now) != 1 {
		t.Fatal("recovery failed")
	}
	check(false)
	if f.state().Servers[id].ClientState(f.now) != 1 {
		t.Fatal("failed before threshold")
	}
	check(false)
	if f.state().Servers[id].ClientState(f.now) != 5 {
		t.Fatal("failure did not trigger maintenance")
	}
	if f.state().Revision != revision {
		t.Fatal("health changed config revision")
	}
	f.change("2002", "PUT", "servers/1/maintenance", map[string]bool{"enabled": true})
	check(true)
	check(true)
	if f.state().Servers[id].Health.Status != "healthy" || f.state().Servers[id].ClientState(f.now) != 5 {
		t.Fatal("recovery cleared manual maintenance")
	}
	f.change("2002", "PUT", "servers/1/maintenance", map[string]bool{"enabled": false})
	s := f.state().Settings
	ttl := int64(60)
	s.DefaultNewTTL = &ttl
	f.change("1001", "PUT", "settings", s)
	f.change("1001", "PUT", "servers/1/new", map[string]any{"enabled": true})
	if v := f.state().Servers[id]; v.NewExpiresAt != nil || v.ClientState(f.now) != 2 {
		t.Fatal("unspecified expiration not unlimited")
	}
	f.change("1001", "PUT", "servers/1/new", map[string]any{"enabled": true, "expiration_mode": "default"})
	expires := *f.state().Servers[id].NewExpiresAt
	f.change("1001", "PUT", "servers/1/crowded", map[string]bool{"enabled": true})
	if f.state().Servers[id].ClientState(f.now) != 3 {
		t.Fatal("crowded did not override New")
	}
	f.change("1001", "PUT", "servers/1/crowded", map[string]bool{"enabled": false})
	f.now = expires
	if f.state().Servers[id].ClientState(f.now) != 1 {
		t.Fatal("New did not expire at boundary")
	}
	f.change("2002", "PATCH", "servers/1", map[string]any{"health_check_url": "https://health.example/changed"})
	check(true)
	check(true)
	if f.state().Servers[id].Health.Status != "unknown" {
		t.Fatal("late probe overwrote changed URL")
	}
}

func TestTombstonesPersistenceAndBootstrapNotReapplied(t *testing.T) {
	f := setup(t)
	f.role("2002")
	f.create("2002", fields(1, "en"))
	f.change("2002", "PUT", "servers/1/disabled", map[string]any{"disabled": true})
	if id := f.create("2002", fields(2, "en")); id != 2 {
		t.Fatal("ID reused")
	}
	f.change("1001", "PUT", "principals/2002", map[string]string{"role": PVOwner})
	f.change("2002", "PUT", "principals/1001", map[string]string{"role": "none"})
	var file string
	if e := f.store.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&file); e != nil {
		t.Fatal(e)
	}
	f.store.Close()
	reopened, e := Open(file, []string{"1001"})
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	st, e := reopened.Read(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if st.Roles["1001"] != "" || st.Roles["2002"] != PVOwner || !st.Servers[1].Disabled || st.NextID != 3 {
		t.Fatal("persistence/bootstrap failure")
	}
}

func TestAPIRejectsAmbiguousInputAndWrongServiceIdentity(t *testing.T) {
	f := setup(t)
	for _, body := range []string{`{"enabled":true,"enabled":false}`, `{"enabled":true} {}`, `null`, `{"enabled":true,}`, `{"enabled":true,"owner_discord_id":"1001"}`} {
		f.expect("1001", "PUT", "servers/1/maintenance", body, 400)
	}
	w := f.call("1001", "POST", "servers", fields(1, "en"), "key", 0)
	if w.Code != 428 {
		t.Fatal("missing revision accepted")
	}
	r := httptest.NewRequest("GET", "https://accounts/internal/natara/v1/me", nil)
	r.Header.Set("X-Discord-User-ID", "1001")
	w = httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("missing TLS accepted")
	}
	u, _ := url.Parse("spiffe://blustone.local/adapter-a")
	leaf := &x509.Certificate{URIs: []*url.URL{u}}
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
	w = httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("adapter identity accepted as Natara")
	}
	u, _ = url.Parse("spiffe://blustone.local/discovery")
	leaf.URIs = []*url.URL{u}
	w = httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("catalog identity gained management scope")
	}
}

func TestConcurrentRegistrationSameInteractionCreatesOneRecord(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	st := f.state()
	command := Command{Actor: "1001", Key: "one_interaction", Action: "server.create", Fingerprint: Fingerprint("POST", "servers", []byte("same")), Expected: st.Revision, Now: f.now}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := f.service.Create(ctx, command, fields(1, "en")); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	if len(f.state().Servers) != 1 || f.state().NextID != 2 {
		t.Fatal("duplicate interaction created multiple records")
	}
	var count int
	if e := f.store.db.QueryRow("SELECT count(*) FROM registry_audit WHERE action='server.create'").Scan(&count); e != nil || count != 1 {
		t.Fatal("audit not atomic", e, count)
	}
}

func TestRealProbeAndAddressRestrictions(t *testing.T) {
	f := setup(t)
	var status atomic.Int32
	status.Store(200)
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cache-Control") != "no-cache" {
			t.Error("probe did not request fresh readiness")
		}
		hits.Add(1)
		if status.Load() == 302 {
			w.Header().Set("Location", "https://forbidden.example/")
		}
		w.WriteHeader(int(status.Load()))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	p, e := NewProbePolicy([]string{u.Host}, []string{"127.0.0.1/32"})
	if e != nil {
		t.Fatal(e)
	}
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	p.TLS.RootCAs = pool
	f.service.Probes = p
	v := fields(1, "en")
	v.HealthCheckURL = srv.URL
	f.create("1001", v)
	for i := 0; i < 2; i++ {
		if e := f.service.CheckHealth(context.Background(), f.handler.Log); e != nil {
			t.Fatal(e)
		}
	}
	if f.state().Servers[1].Health.Status != "healthy" || hits.Load() != 2 {
		t.Fatal("real HTTPS probe failed")
	}
	status.Store(302)
	for i := 0; i < 2; i++ {
		if e := f.service.CheckHealth(context.Background(), f.handler.Log); e != nil {
			t.Fatal(e)
		}
	}
	if f.state().Servers[1].Health.Status != "unhealthy" {
		t.Fatal("redirect counted as healthy")
	}
	p.Networks = nil
	before := hits.Load()
	_ = f.service.CheckHealth(context.Background(), f.handler.Log)
	if hits.Load() != before {
		t.Fatal("unapproved private address contacted")
	}
	for _, address := range []string{"127.0.0.1", "::1", "::ffff:169.254.169.254", "10.0.0.1", "100.64.0.1", "192.0.2.1"} {
		if p.allowsIP(netip.MustParseAddr(address)) {
			t.Fatal("reserved destination permitted", address)
		}
	}
	if p.AllowsURL("https://unlisted.example/") || p.AllowsURL(strings.Replace(srv.URL, "https:", "http:", 1)) {
		t.Fatal("unsafe URL permitted")
	}
}

func TestScheduledMaintenanceBoundaryClearAndPersistence(t *testing.T) {
	f := setup(t)
	f.role("2002")
	id := f.create("2002", fields(1, "en"))
	f.acceptAgreement("2002", id, f.configureAgreement())
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if e := f.service.HealthResult(ctx, id, f.state().Servers[id].Health.Generation, true, f.now); e != nil {
			t.Fatal(e)
		}
	}
	f.change("2002", "PUT", "servers/1/maintenance", map[string]any{"starts_at": "2026-12-14T09:00:00+09:00"})
	start := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	if at := f.state().Servers[id].MaintenanceStartsAt; at == nil || !at.Equal(start) || at.Location() != time.UTC {
		t.Fatal("scheduled time was not normalized to UTC", at)
	}
	f.now = start.Add(-time.Nanosecond)
	if _, available, e := f.service.Resolve(ctx, id); e != nil || !available {
		t.Fatal("maintenance started early", e)
	}
	f.now = start
	if _, available, e := f.service.Resolve(ctx, id); e != nil || available {
		t.Fatal("scheduled maintenance did not block entry at boundary", e)
	}
	c, _, e := f.service.Catalog(ctx, "en")
	if e != nil || len(c.Rows) != 1 || c.Rows[0].State != 5 {
		t.Fatal("catalog did not enter maintenance", e)
	}
	w := f.call("2002", "GET", "servers/1", nil, "", 0)
	var view struct {
		Data struct {
			Active bool `json:"manual_maintenance_active"`
		} `json:"data"`
	}
	if e = json.Unmarshal(w.Body.Bytes(), &view); e != nil || !view.Data.Active {
		t.Fatal("API did not expose derived active state", e)
	}
	f.now = start.Add(90 * 24 * time.Hour)
	for i := 0; i < 2; i++ {
		_ = f.service.HealthResult(ctx, id, f.state().Servers[id].Health.Generation, true, f.now)
	}
	if !f.state().Servers[id].MaintenanceActive(f.now) {
		t.Fatal("maintenance expired or was cleared by healthy probes")
	}
	var file string
	if e = f.store.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&file); e != nil {
		t.Fatal(e)
	}
	f.store.Close()
	reopened, e := Open(file, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	f.store = reopened
	f.service.Repo = reopened
	if !f.state().Servers[id].MaintenanceActive(f.now) {
		t.Fatal("restart lost schedule")
	}
	f.change("2002", "PUT", "servers/1/maintenance", map[string]any{"starts_at": nil})
	if f.state().Servers[id].MaintenanceStartsAt != nil {
		t.Fatal("clear retained schedule")
	}
	if _, available, e := f.service.Resolve(ctx, id); e != nil || !available {
		t.Fatal("clear did not restore healthy entry", e)
	}
	for _, body := range []string{`{}`, `{"starts_at":null,"enabled":false}`, `{"enabled":null}`} {
		f.expect("2002", "PUT", "servers/1/maintenance", body, 422)
	}
	for _, date := range []string{"2026-12-14", "2026-12-14T09:00:00"} {
		f.expect("2002", "PUT", "servers/1/maintenance", map[string]any{"starts_at": date}, 400)
	}
}

func TestImmediateMaintenanceRetryDoesNotMoveStart(t *testing.T) {
	f := setup(t)
	f.create("1001", fields(1, "en"))
	revision := f.state().Revision
	start := f.now
	w := f.call("1001", "PUT", "servers/1/maintenance", map[string]bool{"enabled": true}, "immediate", revision)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	f.now = f.now.Add(time.Hour)
	retry := f.call("1001", "PUT", "servers/1/maintenance", map[string]bool{"enabled": true}, "immediate", revision)
	if retry.Code != 200 || w.Body.String() != retry.Body.String() || !f.state().Servers[1].MaintenanceStartsAt.Equal(start) {
		t.Fatal("retry moved maintenance start")
	}
	future := f.now.Add(time.Hour)
	f.change("1001", "PUT", "servers/1/maintenance", map[string]any{"starts_at": future})
	if f.state().Servers[1].MaintenanceActive(f.now) {
		t.Fatal("moving start into future did not replace active schedule")
	}
}

func TestLegacyMaintenanceFlagMigratesWithoutReopeningServer(t *testing.T) {
	f := setup(t)
	f.create("1001", fields(1, "en"))
	data, e := json.Marshal(f.state())
	if e != nil {
		t.Fatal(e)
	}
	var legacy map[string]any
	if e = json.Unmarshal(data, &legacy); e != nil {
		t.Fatal(e)
	}
	server := legacy["servers"].(map[string]any)["1"].(map[string]any)
	delete(server, "maintenance_starts_at")
	server["manual_maintenance"] = true
	data, e = json.Marshal(legacy)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.store.db.Exec("UPDATE registry_state SET body=? WHERE id=1", data); e != nil {
		t.Fatal(e)
	}
	if at := f.state().Servers[1].MaintenanceStartsAt; at == nil || !at.Equal(time.Unix(0, 0).UTC()) {
		t.Fatal("legacy active flag was lost")
	}
	f.change("1001", "PUT", "servers/1/maintenance", map[string]any{"starts_at": nil})
	var saved []byte
	if e = f.store.db.QueryRow("SELECT body FROM registry_state WHERE id=1").Scan(&saved); e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(saved, []byte(`"manual_maintenance":`)) || f.state().Servers[1].MaintenanceStartsAt != nil {
		t.Fatal("legacy flag survived clear")
	}
}

func TestRemovedDeleteRouteDoesNotDisableServer(t *testing.T) {
	f := setup(t)
	id := f.create("1001", fields(101, "en"))
	before := f.state().Revision
	f.expect("1001", "DELETE", fmt.Sprintf("servers/%d", id), map[string]any{}, 404)
	after := f.state()
	if after.Servers[id].Disabled || after.Revision != before {
		t.Fatal("removed DELETE changed the server")
	}
}

func TestClientHTTPAndSecureProbe(t *testing.T) {
	f := setup(t)
	f.role("2002")
	v := fields(28010, "en")
	v.PublicURL = "http://game.example"
	v.ResourceDownloadURL = "http://resources.example/pack"
	f.create("2002", v)
	check := func() {
		s := f.state().Servers[1]
		if s.PublicURL != v.PublicURL || s.ResourceDownloadURL != v.ResourceDownloadURL {
			t.Fatal("client URLs changed")
		}
	}
	check()
	f.change("2002", "PATCH", "servers/1", map[string]string{"public_url": "https://game.example"})
	f.change("2002", "PATCH", "servers/1", map[string]string{"public_url": v.PublicURL, "resource_download_url": v.ResourceDownloadURL})
	f.expect("2002", "PATCH", "servers/1", map[string]string{"health_check_url": "http://health.example/readyz"}, 422)
	for _, key := range []string{"public_url", "resource_download_url"} {
		for _, bad := range []string{"ftp://game.example", "http://user@game.example", "http://game.example/?key=x", "http://game.example/#section", "http:///path"} {
			f.expect("2002", "PATCH", "servers/1", map[string]string{key: bad}, 422)
		}
	}
	check()
}

func TestCatalogExposesOnlyKnownMaintenanceFlag(t *testing.T) {
	f := setup(t)
	for i, flag := range []*bool{nil, new(bool), new(bool)} {
		if i == 2 {
			*flag = true
		}
		f.handler.PlatformMaintenance = func() *bool { return flag }
		w := f.call("1001", "GET", "catalog", nil, "", 0)
		var response struct{ Data map[string]any }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil {
			t.Fatal(w.Body.String())
		}
		v, ok := response.Data["platform_maintenance"]
		if (flag == nil && ok) || (flag != nil && v != *flag) {
			t.Fatal(response.Data)
		}
	}
}
