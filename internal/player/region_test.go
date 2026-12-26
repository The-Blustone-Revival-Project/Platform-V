// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"blustone-platformv/internal/region"
	"blustone-platformv/internal/registry"
)

func TestRegionalPreferences(t *testing.T) {
	s := fixture(t)
	now := time.Date(2027, 1, 2, 1, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	id := link(t, s, "3001").PVID
	h := Handler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage"}}}
	request := func(path, key, fields string, want int) map[string]any {
		t.Helper()
		method, body := "GET", ""
		if fields != "" {
			method = "PUT"
			body = fmt.Sprintf(`{"confirm_pvid":%d,%s}`, id, fields)
		}
		r := trustedRequest(method, "me/"+path, body, "3001")
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s expected %d, got %d %s", path, key, want, w.Code, w.Body.String())
		}
		if want != 200 {
			return nil
		}
		var out struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Data
	}
	first := request("country", "", "", 200)
	if first["country_code"] != nil || len(first["supported_country_codes"].([]any)) != 246 {
		t.Fatal("unexpected choices")
	}
	request("country", "missing", `"country_code":"JP"`, 422)
	request("country", "unsupported", `"country_code":"VS","expected_country_code":null`, 422)
	a := request("country", "first", `"country_code":"JP","expected_country_code":null`, 200)
	if a["changes_remaining"] != float64(1) {
		t.Fatal(a)
	}
	request("country", "stale", `"country_code":"CA","expected_country_code":null`, 409)
	for range 2 {
		changed := request("country", "change", `"country_code":"CA","expected_country_code":"JP"`, 200)
		if changed["changes_remaining"] != float64(0) {
			t.Fatal(changed)
		}
	}
	request("country", "again", `"country_code":"JP","expected_country_code":"CA"`, 409)
	req := `"mode":"manual","revision":0,"time_zone":"Asia/Tokyo"`
	request("time-zone", "bad", strings.Replace(req, "Asia/Tokyo", "Local", 1), 422)
	request("time-zone", "manual", req, 200)
	request("time-zone", "stale", req, 409)
	ctx := region.WithLogin(t.Context(), &region.Login{Country: "US", Estimate: func() string { t.Error("manual lookup"); return "Europe/Oslo" }})
	if e := s.Store.Transaction(ctx, func(tx *sql.Tx) error { return region.ApplyLogin(ctx, tx, id, now) }); e != nil {
		t.Fatal(e)
	}
	if request("country", "", "", 200)["country_code"] != "CA" {
		t.Fatal("overwrote flag")
	}
	pending := request("time-zone", "move", `"mode":"manual","revision":1,"time_zone":"Europe/Oslo"`, 200)
	if pending["time_zone"] != "Asia/Tokyo" || pending["pending_time_zone"] != "Europe/Oslo" || pending["effective_at_utc"] != float64(now.Add(14*time.Hour).Unix()) {
		t.Fatal(pending)
	}
	now = now.Add(14 * time.Hour)
	due := request("time-zone", "", "", 200)
	if due["time_zone"] != "Europe/Oslo" || due["pending_time_zone"] != nil {
		t.Fatal(due)
	}
	automatic := request("time-zone", "auto", `"mode":"automatic","revision":2`, 200)
	if automatic["time_zone"] != "Europe/Oslo" || automatic["mode"] != "automatic" {
		t.Fatal(automatic)
	}
	// Both the browser and the multi-service request start from this signed PV record.
	if e := s.change(ctx, func(st *State, tx *sql.Tx) error {
		raw, e := s.pvBrowserExport(ctx, tx, st, id)
		if e != nil {
			return e
		}
		var doc struct {
			Payload struct {
				Code string         `json:"country_code"`
				Used bool           `json:"country_change_used"`
				Time map[string]any `json:"supply_time"`
			} `json:"payload"`
		}
		if e = json.Unmarshal(raw, &doc); e != nil {
			return e
		}
		if doc.Payload.Code != "CA" || !doc.Payload.Used || doc.Payload.Time["time_zone"] != "Europe/Oslo" {
			t.Fatal("missing regional settings in export")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestUpgradeKeepsCurrentUTCSupplyDay(t *testing.T) {
	s := fixture(t)
	now := time.Date(2027, 3, 1, 23, 30, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	s.Accounts.Now = s.Now
	ctx := familyContext(t.Context(), 4)
	// Simulate a guest with existing world visits but no regional settings.
	old, err := s.Accounts.Register(ctx, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	id := old.Account.PVID
	login := func(estimate string) {
		t.Helper()
		hints := &region.Login{Country: "US", Estimate: func() string { return estimate }}
		if _, e := s.Accounts.Authenticate(region.WithLogin(ctx, hints), "_SR", id, old.VSToken); e != nil {
			t.Fatal(e)
		}
	}
	read := func() region.Profile {
		t.Helper()
		var p region.Profile
		if e := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
			var err error
			p, err = region.Load(ctx, tx, id, now)
			return err
		}); e != nil {
			t.Fatal(e)
		}
		return p
	}
	login("Asia/Tokyo")
	p := read()
	if p.Clock(now) != nil || p.Pending != "Asia/Tokyo" || p.Effective != now.Add(30*time.Minute).Unix() {
		t.Fatal("old UTC schedule interrupted", p)
	}
	login("")
	if read() != p {
		t.Fatal("lookup miss cleared pending zone")
	}
	now = now.Add(30 * time.Minute)
	login("invalid")
	if p := read(); p.Zone != "Asia/Tokyo" || p.Pending != "" {
		t.Fatal("effective zone lost", p)
	}
}
