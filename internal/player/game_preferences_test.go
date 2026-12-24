// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/httpapi"
	"blustone-platformv/internal/pushoptions"
	"blustone-platformv/internal/registry"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestNativeAndNataraShareGuestPreferencesAfterLinking(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	guest, err := s.Accounts.Register(ctx, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	native := httpapi.Handler{Config: httpapi.Config{AppCode: "_SR"}, GameOptions: func(ctx context.Context, id uint32, otp string, patch []pushoptions.Option, writing bool) ([]pushoptions.Option, error) {
		return pushoptions.Native(ctx, s.Store, "_SR", id, otp, patch, writing, s.now())
	}}
	form := url.Values{"app_code": {"_SR"}, "app_ver": {"2.8.0.1"}, "market": {"1"}, "pvid": {strconv.FormatUint(uint64(guest.Account.PVID), 10)}, "otp": {guest.OTP}}
	callNative := func(path string, want int) []pushoptions.Option {
		t.Helper()
		r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		native.ServeHTTP(w, r)
		var out struct {
			Code int                  `json:"result_code"`
			Data []pushoptions.Option `json:"ret_data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Code != want {
			t.Fatal(w.Body.String(), err)
		}
		return out.Data
	}
	form.Set("option", `[{"id":"hot_deal","is_active":1},{"id":"do_not_disturb","is_active":1}]`)
	callNative("/push/SetOption", 1)
	form.Del("option")
	h := Handler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage"}}}
	callBot := func(method, body, actor, key string, want int) []pushoptions.Option {
		t.Helper()
		r := trustedRequest(method, "me/game-notifications", body, actor)
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
		if want != 200 {
			return nil
		}
		var out struct {
			Data struct {
				Options  []pushoptions.Option `json:"options"`
				Delivery bool                 `json:"delivery_implemented"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || !out.Data.Delivery {
			t.Fatal(w.Body.String(), err)
		}
		return out.Data.Options
	}
	callBot("GET", "", "2001", "", 404)
	ticket, err := s.WebToken(ctx, guest.Account.PVID, guest.OTP)
	if err != nil {
		t.Fatal(err)
	}
	var attempt Attempt
	if err = s.change(ctx, func(st *State, _ *sql.Tx) error { attempt = st.Attempts["link:"+digest(ticket)]; return nil }); err != nil {
		t.Fatal(err)
	}
	v, err := s.Complete(ctx, attempt, DiscordUser{ID: "2001"})
	if err != nil {
		t.Fatal(err)
	}
	rows := callBot("GET", "", "2001", "", 200)
	if rows[2].Active != 1 || rows[0].Active != 1 {
		t.Fatal("guest preferences lost on linking", rows)
	}
	link(t, s, "2002")
	other := callBot("GET", "", "2002", "", 200)
	if other[2].Active != 0 {
		t.Fatal("cross-account preferences exposed")
	}
	body := `{"options":[{"id":"hot_deal","is_active":0},{"id":"friend_request","is_active":1}]}`
	callBot("PATCH", body, "2001", "game-preferences-change", 200)
	callBot("PATCH", body, "2001", "game-preferences-change", 200)
	callNative("/push/GetOption", 3) // Linking revoked the old guest credential.
	fresh, err := s.Accounts.Authenticate(ctx, "_SR", v.PVID, v.Token)
	if err != nil {
		t.Fatal(err)
	}
	form.Set("otp", fresh.OTP)
	rows = callNative("/push/GetOption", 1)
	if rows[2].Active != 0 || rows[4].Active != 1 || rows[0].Active != 1 {
		t.Fatal("Natara and native settings diverged", rows)
	}
	servers, _ := s.Servers(ctx)
	command(t, s, "2001", "preferences-export", func(st *State, tx *sql.Tx) (any, error) {
		r, err := s.DataRequest(ctx, tx, st, "2001", "export", 0, servers)
		if err == nil && !strings.Contains(string(r.Export), "game_notification_preferences") {
			t.Fatal("preferences missing from export")
		}
		return cleanRequest(r), err
	})
	command(t, s, "2001", "preferences-delete", func(st *State, tx *sql.Tx) (any, error) {
		r, err := s.DataRequest(ctx, tx, st, "2001", "deletion", v.PVID, servers)
		return cleanRequest(r), err
	})
	callNative("/push/GetOption", 3)
}
