// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/region"
)

// Cross-service test vector shared with Transport. Family bytes are 1..32.
const equipmentAlias = "23297f4c76ea2a56866334d05a7643ac17aeff95543e4adcae14be03dfc151dd"
const promote = "/card_handler/RankUpEquipment"

func familyContext(ctx context.Context, world int32) context.Context {
	var f [32]byte
	for i := range f {
		f[i] = byte(i + 1)
	}
	return accounts.WithFamily(accounts.WithServerSelection(ctx, world), f)
}

func TestLoginBoundEquipmentProof(t *testing.T) {
	s := fixture(t)
	h := configureTestValidator(t, s, true)
	ctx := region.WithLogin(familyContext(t.Context(), 4), &region.Login{Estimate: func() string { return "Asia/Tokyo" }})
	a, err := s.Accounts.Register(ctx, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	id := a.Account.PVID
	request := func(want int, path, extra string) map[string]any {
		t.Helper()
		body := fmt.Sprintf(`{"pvid":%d,%s}`, id, extra)
		r := trustedRequest("POST", "unused", body, "2001")
		game, _ := url.Parse(testGameIdentity)
		r.TLS.PeerCertificates[0].URIs = []*url.URL{game}
		r.URL.Path = "/internal/accounts/v1/" + path
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("expected %d, received %d", want, w.Code)
		}
		if want == 404 {
			return nil
		}
		var out map[string]any
		if json.Unmarshal(w.Body.Bytes(), &out) != nil || strings.Contains(w.Body.String(), equipmentAlias) {
			t.Fatal("invalid validation response")
		}
		return out
	}
	proof := fmt.Sprintf(`"operation":%q,"session":%q`, promote, equipmentAlias)
	// Both former split endpoints must be absent, even with a valid proof.
	request(404, "validate", proof)
	request(404, "world-context", fmt.Sprintf(`"otp":%q`, a.OTP))
	// No preceding gameplay request or OTP cache warmup.
	out := request(200, "resolve-player-context", proof+`,"omit_friends":true`)
	data := out["world_context"].(map[string]any)
	clock := data["activity_clock"].(map[string]any)
	if data["country_code"] != "" || clock["offset_seconds"] != float64(32400) || len(clock["boundaries_utc"].([]any)) != 5 || len(clock) != 2 {
		t.Fatal("missing or overshared scheduling data")
	}
	if out["valid"] != true || data["world_id"] != float64(4) || data["vip_exp"] == nil || data["friend_vip"] != nil {
		t.Fatal("wrong context")
	}
	daily := fmt.Sprintf(`"otp":%q,"reward_day":%q`, a.OTP, veteranDay(s.now(), &region.Clock{Offset: 32400}))
	request(409, "daily-veteran", fmt.Sprintf(`"otp":%q,"reward_day":"1970-01-01"`, a.OTP))
	request(400, "daily-veteran", proof)
	request(400, "daily-veteran", daily+`,"amount":1000`)
	request(401, "daily-veteran", strings.Replace(daily, a.OTP, "invalid", 1))
	request(409, "daily-veteran", fmt.Sprintf(`"otp":%q,"utc_day":"1970-01-01"`, a.OTP))
	for _, prev := range []float64{0, 20} {
		receipt := request(200, "daily-veteran", daily)
		if receipt["cur"] != float64(20) || receipt["prev"] != prev {
			t.Fatal("incorrect daily credit", receipt)
		}
	}
	full := request(200, "resolve-player-context", fmt.Sprintf(`"otp":%q`, a.OTP))
	if full["world_context"].(map[string]any)["vip_exp"] != float64(20) {
		t.Fatal("XP missing from context")
	}
	if full["world_context"].(map[string]any)["friend_vip"] == nil {
		t.Fatal("missing friend context")
	}
	request(400, "daily-veteran", daily+`,"source":"unknown"`)
	for _, prev := range []float64{20, 40} {
		r := request(200, "daily-veteran", daily+`,"source":"goals"`)
		if r["prev"] != prev || r["cur"] != 40.0 {
			t.Fatal(r)
		}
	}
	for _, extra := range []string{proof + `,"otp":null`, proof + `,"otp":""`, proof + `,"otp":"invalid"`, strings.Replace(proof, promote, "/gym/RankUp", 1), `"session":"short"`} {
		request(400, "resolve-player-context", extra)
	}
	request(400, "resolve-player-context", proof+`,"include_world_context":true`)
	request(401, "resolve-player-context", strings.Replace(proof, equipmentAlias, strings.Repeat("0", 64), 1))
	next, e := s.Accounts.Authenticate(accounts.WithServerSelection(ctx, 5), "_SR", id, a.VSToken)
	if e != nil {
		t.Fatal(e)
	}
	request(401, "resolve-player-context", proof)
	request(401, "resolve-player-context", fmt.Sprintf(`"otp":%q`, next.OTP))
	if _, e = s.Accounts.Authenticate(ctx, "_SR", id, a.VSToken); e != nil {
		t.Fatal(e)
	}
	request(200, "resolve-player-context", proof)
	// Another account takes this transport. Old session-only authority must end.
	if _, e = s.Accounts.Register(ctx, "_SR"); e != nil {
		t.Fatal(e)
	}
	request(401, "resolve-player-context", proof)
	if _, e = s.Accounts.Authenticate(ctx, "_SR", id, a.VSToken); e != nil {
		t.Fatal(e)
	}
	if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error { return s.Store.SetCredentials(ctx, tx, id, nil) }); e != nil {
		t.Fatal(e)
	}
	request(401, "resolve-player-context", proof)
	if _, e = s.Accounts.Authenticate(ctx, "_SR", id, a.VSToken); e != nil {
		t.Fatal(e)
	}
	later := s.now().Add(31 * 24 * time.Hour)
	s.Now = func() time.Time { return later }
	request(401, "resolve-player-context", proof)
}

func TestConcurrentTitlesAndPlatformExclusivity(t *testing.T) {
	for _, platform := range []bool{false, true} {
		s := fixture(t)
		s.Accounts.DefaultApp = "_SR"
		s.Accounts.GameApps = map[int32]string{7: "_OTHER"}
		s.Accounts.PlatformExclusive = platform
		ctx := familyContext(t.Context(), 4)
		a, e := s.Accounts.Register(ctx, "_SR")
		if e != nil {
			t.Fatal(e)
		}
		id := a.Account.PVID
		if _, e = s.Accounts.Authenticate(ctx, "_OTHER", id, a.VSToken); e == nil {
			t.Fatal("title used wrong world")
		}
		b, e := s.Accounts.Authenticate(accounts.WithServerSelection(t.Context(), 7), "_OTHER", id, a.VSToken)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = s.ResolvePlayerContext(ctx, id, b.OTP, 7, "", false); e != nil {
			t.Fatal(e)
		}
		if _, e = s.ResolvePlayerContext(ctx, id, a.OTP, 4, "", false); (e == nil) == platform {
			t.Fatal("wrong OTP exclusivity", platform, e)
		}
		if _, e = s.ResolvePlayerContext(ctx, id, "", 4, equipmentAlias, false); (e == nil) == platform {
			t.Fatal("wrong alias exclusivity", platform, e)
		}
		if _, e = s.ResolvePlayerContext(ctx, id, b.OTP, 4, "", false); e == nil {
			t.Fatal("cross-title OTP accepted")
		}
		if _, e = s.Accounts.Authenticate(accounts.WithServerSelection(ctx, 4), "_SR", id, a.VSToken); e != nil {
			t.Fatal(e)
		}
		if _, e = s.ResolvePlayerContext(ctx, id, a.OTP, 4, "", false); e == nil {
			t.Fatal("old OTP survived")
		}
		if _, e = s.ResolvePlayerContext(ctx, id, b.OTP, 7, "", false); (e == nil) == platform {
			t.Fatal("second title rotation")
		}
		if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error { return s.Store.SetCredentials(ctx, tx, id, nil) }); e != nil {
			t.Fatal(e)
		}
		if _, e = s.ResolvePlayerContext(ctx, id, b.OTP, 7, "", false); e == nil {
			t.Fatal("account revocation missed a title")
		}
	}
}

func TestVeteranDailyAccountWide(t *testing.T) {
	s := fixture(t)
	ctx := familyContext(t.Context(), 4)
	a, err := s.Accounts.Register(ctx, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	id := a.Account.PVID
	claim := func(day string) (veteranReceipt, error) {
		var v veteranReceipt
		err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
			var e error
			v, e = creditDailyVeteran(tx, id, day)
			return e
		})
		return v, err
	}
	// Two independent writers share one account key, without a world or save ID.
	results := make(chan veteranReceipt, 2)
	for range 2 {
		go func() {
			v, e := claim("2026-12-31")
			if e != nil {
				t.Error(e)
			}
			results <- v
		}()
	}
	first, second := <-results, <-results
	if first.Current != 20 || second.Current != 20 || first.Previous+second.Previous != 20 {
		t.Fatal(first, second)
	}
	if v, e := claim("2027-01-01"); e != nil || v != (veteranReceipt{20, 40}) {
		t.Fatal(v, e)
	}
	if v, e := claim("2026-12-31"); e != nil || v != (veteranReceipt{40, 40}) {
		t.Fatal(v, e)
	}
	if err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		data, e := socialExport(tx, id)
		if e != nil {
			return e
		}
		if data["vip_exp"] != uint32(40) || data["last_veteran_sign_in_day"] != "2027-01-01" {
			t.Error("missing Veteran data in export")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

}

func TestVeteranLocalReset(t *testing.T) {
	boundary := time.Date(2027, 1, 1, 23, 0, 0, 0, time.UTC)
	tokyo := &region.Clock{Offset: 9 * 3600}
	if veteranDay(boundary.Add(-time.Second), tokyo) != "2027-01-01" || veteranDay(boundary, tokyo) != "2027-01-02" || veteranDay(boundary.Add(time.Hour), tokyo) != "2027-01-02" || veteranDay(boundary, nil) != "2027-01-01" {
		t.Fatal("expected local 08:00")
	}
}
