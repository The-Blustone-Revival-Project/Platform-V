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
	ctx := familyContext(t.Context(), 4)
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
		var out map[string]any
		if json.Unmarshal(w.Body.Bytes(), &out) != nil || strings.Contains(w.Body.String(), equipmentAlias) {
			t.Fatal("invalid validation response")
		}
		return out
	}
	proof := fmt.Sprintf(`"operation":%q,"session":%q`, promote, equipmentAlias)
	// No preceding gameplay request or OTP cache warmup.
	out := request(200, "validate", proof+`,"include_world_context":true,"omit_friends":true`)
	data := out["world_context"].(map[string]any)
	if out["valid"] != true || data["world_id"] != float64(4) || data["vip_exp"] == nil || data["friend_vip"] != nil {
		t.Fatal("wrong context")
	}
	full := request(200, "validate", fmt.Sprintf(`"otp":%q,"include_world_context":true`, a.OTP))
	if full["world_context"].(map[string]any)["friend_vip"] == nil {
		t.Fatal("missing friend context")
	}
	for _, extra := range []string{proof + `,"otp":null`, proof + `,"otp":""`, proof + `,"otp":"invalid"`, strings.Replace(proof, promote, "/gym/RankUp", 1), `"session":"short"`} {
		request(400, "validate", extra)
	}
	request(400, "world-context", proof)
	request(401, "validate", strings.Replace(proof, equipmentAlias, strings.Repeat("0", 64), 1))
	next, e := s.Accounts.Authenticate(accounts.WithServerSelection(ctx, 5), "_SR", id, a.VSToken)
	if e != nil {
		t.Fatal(e)
	}
	request(401, "validate", proof)
	request(401, "validate", fmt.Sprintf(`"otp":%q`, next.OTP))
	if _, e = s.Accounts.Authenticate(ctx, "_SR", id, a.VSToken); e != nil {
		t.Fatal(e)
	}
	request(200, "validate", proof)
	// Another account takes this transport. Old session-only authority must end.
	if _, e = s.Accounts.Register(ctx, "_SR"); e != nil {
		t.Fatal(e)
	}
	request(401, "validate", proof)
	if _, e = s.Accounts.Authenticate(ctx, "_SR", id, a.VSToken); e != nil {
		t.Fatal(e)
	}
	if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error { return s.Store.SetCredentials(ctx, tx, id, nil) }); e != nil {
		t.Fatal(e)
	}
	request(401, "validate", proof)
	if _, e = s.Accounts.Authenticate(ctx, "_SR", id, a.VSToken); e != nil {
		t.Fatal(e)
	}
	later := s.now().Add(31 * 24 * time.Hour)
	s.Now = func() time.Time { return later }
	request(401, "validate", proof)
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
		if _, e = s.validateWorld(ctx, id, b.OTP, 7); e != nil {
			t.Fatal(e)
		}
		if _, e = s.validateWorld(ctx, id, a.OTP, 4); (e == nil) == platform {
			t.Fatal("wrong OTP exclusivity", platform, e)
		}
		if _, e = s.validateRequest(ctx, id, "", 4, equipmentAlias, true, false); (e == nil) == platform {
			t.Fatal("wrong alias exclusivity", platform, e)
		}
		if _, e = s.validateWorld(ctx, id, b.OTP, 4); e == nil {
			t.Fatal("cross-title OTP accepted")
		}
		if _, e = s.Accounts.Authenticate(accounts.WithServerSelection(ctx, 4), "_SR", id, a.VSToken); e != nil {
			t.Fatal(e)
		}
		if _, e = s.validateWorld(ctx, id, a.OTP, 4); e == nil {
			t.Fatal("old OTP survived")
		}
		if _, e = s.validateWorld(ctx, id, b.OTP, 7); (e == nil) == platform {
			t.Fatal("second title rotation")
		}
		if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error { return s.Store.SetCredentials(ctx, tx, id, nil) }); e != nil {
			t.Fatal(e)
		}
		if _, e = s.validateWorld(ctx, id, b.OTP, 7); e == nil {
			t.Fatal("account revocation missed a title")
		}
	}
}
