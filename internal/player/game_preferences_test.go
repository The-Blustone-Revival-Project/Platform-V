// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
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
	ctx := accounts.WithServerSelection(context.Background(), 4)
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
				Overrides map[int32][]pushoptions.Option `json:"world_overrides"`
				Options   []pushoptions.Option           `json:"options"`
				Delivery  bool                           `json:"delivery_implemented"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || !out.Data.Delivery {
			t.Fatal(w.Body.String(), err)
		}
		return (pushoptions.Preferences{Options: out.Data.Options, Worlds: out.Data.Overrides}).ForWorld(4)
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
	body := `{"server_id":4,"options":[{"id":"hot_deal","is_active":0},{"id":"friend_request","is_active":1}]}`
	callBot("PATCH", body, "2001", "game-preferences-change", 200)
	callBot("PATCH", body, "2001", "game-preferences-change", 200)
	callNative("/push/GetOption", 1) // Linking preserves the active game OTP.
	v, err = s.Complete(ctx, Attempt{}, DiscordUser{ID: "2001"})
	if err != nil {
		t.Fatal(err)
	}
	callNative("/push/GetOption", 3) // First Discord sign-in replaces the guest credential.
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

func TestGlobalMuteAndDuplicateDMFailure(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	noticeClock(s)
	who := link(t, s, "2001")
	noticePrefs(t, s, "2001", NotificationPreferences{Account: true})
	noticeFreeze(t, s, who.PVID)
	jobs, err := s.nextNotices(ctx, 1)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err)
	}
	n := jobs[0]
	check := func(want bool) {
		t.Helper()
		if e := s.noticeChange(ctx, func(st *noticeState, tx *sql.Tx) error {
			ok, e := s.preferenceAllows(ctx, tx, st, n)
			if e != nil || ok != want {
				t.Fatal("account notices", ok, e)
			}
			return nil
		}); e != nil {
			t.Fatal(e)
		}
	}
	check(true)
	handler := NotificationHandler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"notifications"}}}
	report := func(expect string) {
		r := trustedRequest("POST", "unused", `{"id":"`+n.ID+`"}`, "")
		r.URL.Path = "/internal/natara/v1/notifications/dm-unavailable"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), expect) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	report(`"applied":true`)
	check(false)
	if decision, e := s.authorizeNotice(ctx, n.ID); e != nil || decision["allowed"] != false {
		t.Fatal("pending delivery", e)
	}
	h := Handler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage"}}}
	patch := func(body, key string, want int) {
		r := trustedRequest("PATCH", "me/game-notifications", body, "2001")
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	patch(`{"options":[],"server_id":null}`, "null-world-settings", 400)
	patch(`{"options":[],"global_do_not_disturb":true}`, "mixed-settings", 400)
	patch(`{"options":[],"server_id":999}`, "missing-world-settings", 409)
	patch(`{"global_do_not_disturb":false}`, "manual-mute-reset", 200)
	report(`"applied":false`)
	check(true)
	patch(`{"global_do_not_disturb":true}`, "manual-mute-set", 200)
	check(false)
}
