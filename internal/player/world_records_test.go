// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorldRecordsAndResetBoundary(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	a := link(t, s, "3001")
	configureTestValidator(t, s, true)
	enable := func(on bool) {
		if e := s.Registry.Repo.System(ctx, func(st *registry.State) error {
			v := st.Servers[4]
			v.Languages = []string{"en"}
			v.Localizations = map[string]registry.Text{"en": {Name: "Test"}}
			v.Health.Status = "healthy"
			v.SupportsReset = on
			st.Servers[4] = v
			return nil
		}); e != nil {
			t.Fatal(e)
		}
	}
	enable(true)
	jobs := 0
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			Payload map[string]string
			TTL     int `json:"ttl_seconds"`
		}
		if r.URL.Path != "/fixture-reset-world-4/submit" || json.NewDecoder(r.Body).Decode(&msg) != nil || msg.TTL != 300 || msg.Payload["pvid"] != fmt.Sprint(a.PVID) || msg.Payload["server_id"] != "4" || len(msg.Payload) != 3 || r.Header.Get("Idempotency-Key") == "" {
			t.Error("incorrect reset scope")
		}
		jobs++
		fmt.Fprint(w, `{"id":"abc","replayed":false}`)
	}))
	defer broker.Close()
	s.Privacy = &PrivacyQueues{producer: &privacyClient{broker.Client(), broker.URL + "/"}}
	if e := s.ConfigureRecords("4", "4"); e != nil {
		t.Fatal(e)
	}
	h := Handler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage"}}}
	call := func(id uint32, want int) {
		body := fmt.Sprintf(`{"server_id":4,"confirm_pvid":%d}`, id)
		r := trustedRequest("POST", "me/world-reset", body, "3001")
		r.Header.Set("Idempotency-Key", "reset-key")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
	call(a.PVID, 409)
	sqlRun := func(q string) {
		if e := s.Store.Transaction(ctx, func(tx *sql.Tx) error { _, err := tx.Exec(q, a.PVID); return err }); e != nil {
			t.Fatal(e)
		}
	}
	sqlRun("INSERT OR REPLACE INTO account_visits VALUES(?,4,1,2)")
	call(a.PVID+1, 409)
	r := trustedRequest("GET", "me/reset-worlds", "", "3001")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), "Test") {
		t.Fatal(w.Body.String())
	}
	call(a.PVID, 200)
	enable(false)
	call(a.PVID, 409)
	if jobs != 1 {
		t.Fatal("unexpected reset jobs")
	}
	p := map[string]string{"type": "player.progress.v1", "server_id": "4", "pvid": fmt.Sprint(a.PVID), "revision": "2", "occurred_at": "123", "projection": base64.RawURLEncoding.EncodeToString([]byte(`{"lifetime":{"counts":{"days":7,"gem_rank_5":2,"gem_type_12_3":2,"gem_mileage":3},"hunter_pulls":{"009":12},"hunters":{"009":"2026-12-25"}},"run":{},"resets":2}`))}
	if s.acceptRecord(ctx, 5, p) == nil {
		t.Fatal("wrong publisher")
	}
	// Exercise the real claim and acknowledgement client with a synthetic broker.
	acked := false
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mypage-world-4/claim":
			if acked {
				w.WriteHeader(204)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"id": "delivery", "lease": "token", "payload": p})
		case "/mypage-world-4/jobs/delivery/ack":
			var ack map[string]string
			if json.NewDecoder(r.Body).Decode(&ack) != nil || ack["lease"] != "token" {
				t.Error("bad ack")
			}
			acked = true
			w.WriteHeader(204)
		default:
			t.Error("unexpected worker request")
			w.WriteHeader(404)
		}
	}))
	defer feed.Close()
	s.Privacy.producer = &privacyClient{feed.Client(), feed.URL + "/"}
	if err := s.collectRecords(ctx, 4); err != nil || !acked {
		t.Fatal("worker failed", err)
	}
	for _, rev := range []string{"2", "1"} {
		p["revision"] = rev
		if rev == "1" {
			p["projection"] = "e30"
		}
		if e := s.acceptRecord(ctx, 4, p); e != nil {
			t.Fatal(e)
		}
	}
	stats, e := s.Statistics(ctx, a.PVID)
	if e != nil || len(stats.Records) != 1 || stats.Records[0].Snapshot.Lifetime.Counts["days"] != 7 || !stats.Records[0].Honor {
		t.Fatal(stats, e)
	}
	life := stats.Records[0].Snapshot.Lifetime
	if life.HunterPulls["009"] != 12 {
		t.Fatal("pull history lost")
	}
	stats.omitPullHistory()
	body, e := json.Marshal(stats)
	if e != nil || strings.Contains(string(body), "hunter_pulls") {
		t.Fatal("private pulls in profile", e)
	}
	// My Info reads snapshot[run.value] even though the queue calls it projection.
	var page struct {
		Records []struct {
			Snapshot map[string]json.RawMessage `json:"snapshot"`
		} `json:"records"`
	}
	if err := json.Unmarshal(body, &page); err != nil || len(page.Records) != 1 ||
		page.Records[0].Snapshot["lifetime"] == nil || page.Records[0].Snapshot["run"] == nil {
		t.Fatal("My Info requires both lifetime and run under records[].snapshot", err)
	}
	if life.Hunters["009"] != "2026-12-25" || life.Counts["gem_rank_5"] != 2 || life.Counts["gem_type_12_3"] != 2 || life.Counts["gem_mileage"] != 3 {
		t.Fatal(life)
	}
	sqlRun("DELETE FROM account_visits WHERE pvid=?")
	sqlRun("DELETE FROM world_records WHERE pvid=?")
	if e = s.acceptRecord(ctx, 4, p); e != nil {
		t.Fatal(e)
	}
	if stats, e = s.Statistics(ctx, a.PVID); e != nil || len(stats.Records) != 0 {
		t.Fatal("late delivery recreated erased history")
	}
}
