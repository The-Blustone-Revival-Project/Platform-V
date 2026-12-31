// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/nicknames"
	"blustone-platformv/internal/registry"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestValidationIncludesDisplayIdentityAndRequiresOwnScope(t *testing.T) {
	s := fixture(t)
	s.Nicknames = nicknames.New(nil, nil)
	ctx := context.Background()
	v, e := s.Complete(ctx, Attempt{}, DiscordUser{ID: "2001", Username: "discord-user", GlobalName: "Discord Display"})
	if e != nil {
		t.Fatal(e)
	}
	login, e := s.Accounts.Authenticate(accounts.WithServerSelection(ctx, 4), "_SR", v.PVID, v.Token)
	if e != nil {
		t.Fatal(e)
	}
	_ = s.change(ctx, func(st *State, _ *sql.Tx) error {
		identity := st.Links["2001"]
		identity.Photo = strings.Repeat("a", 43) + ".png"
		st.Links["2001"] = identity
		return nil
	})
	h := configureTestValidator(t, s, true)
	body, _ := json.Marshal(map[string]any{"pvid": v.PVID, "otp": login.OTP})
	request := trustedRequest("POST", "unused", string(body), "2001")
	request.URL.Path = "/internal/accounts/v1/resolve-player-context"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, request)
	if w.Code != 403 {
		t.Fatal("manage certificate accepted by validation", w.Code)
	}
	game, _ := url.Parse("spiffe://blustone.local/game/classic")
	request.TLS.PeerCertificates[0].URIs = []*url.URL{game}
	request = request.Clone(ctx)
	request.Body = io.NopCloser(bytes.NewReader(body))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, request)
	if w.Code != 200 || strings.Contains(w.Body.String(), "Discord Display") || !strings.Contains(w.Body.String(), "/profiles/") || strings.Contains(w.Body.String(), "discord_id") {
		t.Fatal(w.Code, w.Body.String())
	}
	natara := Handler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage", "nickname_approve"}}}
	rename := trustedRequest("PUT", "me/nickname", `{"nickname":"ChosenName","approval":{"decision_id":"chosen_name","model":"test","policy_version":"v1"}}`, "2001")
	w = httptest.NewRecorder()
	natara.ServeHTTP(w, rename)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	result, e := s.ResolvePlayerContext(ctx, v.PVID, login.OTP, 4, "", true)
	if e != nil || result.DisplayName != "ChosenName" {
		t.Fatal(result, e)
	}
	// A later Discord login updates the source name but preserves the selected nickname.
	_, e = s.Complete(ctx, Attempt{}, DiscordUser{ID: "2001", Username: "new-user", GlobalName: "Changed Discord"})
	if e != nil {
		t.Fatal(e)
	}
	result, _ = s.ResolvePlayerContext(ctx, v.PVID, login.OTP, 4, "", true)
	if result.DisplayName != "ChosenName" {
		t.Fatal(result)
	}
	reset := trustedRequest("PUT", "me/nickname", `{"nickname":null,"approval":{"decision_id":"null_name","model":"test","policy_version":"v1"}}`, "2001")
	reset.Header.Set("Idempotency-Key", "reset")
	w = httptest.NewRecorder()
	natara.ServeHTTP(w, reset)
	if w.Code != 422 {
		t.Fatal(w.Body.String())
	}
	result, _ = s.ResolvePlayerContext(ctx, v.PVID, login.OTP, 4, "", true)
	if result.DisplayName != "ChosenName" {
		t.Fatal(result)
	}
	command(t, s, "1001", "freeze", func(_ *State, tx *sql.Tx) (any, error) { return nil, s.Freeze(ctx, tx, v.PVID, true, nil) })
	if _, e = s.ResolvePlayerContext(ctx, v.PVID, login.OTP, 4, "", true); e == nil {
		t.Fatal("frozen credential validated")
	}
}

func TestExportOwnedServersAndDeletionErasesRowsPreservingIDs(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	v := link(t, s, "2001")
	now := s.now()
	e := s.Registry.Repo.System(ctx, func(st *registry.State) error {
		st.Roles["2001"] = registry.ServerOwner
		st.Servers[4] = registry.Server{ID: 4, Owner: "2001", Fields: registry.Fields{PublicURL: "https://owner.example", ResourceVersion: 77, ResourceDownloadURL: "https://owner.example/pack", HealthCheckURL: "https://owner.example/ready", Languages: []string{"en"}, Localizations: map[string]registry.Text{"en": {Name: "Owner's world"}}}, CreatedAt: now.Add(-time.Hour), ContactHistory: []registry.ContactRecord{{DiscordID: "2001", At: now}}}
		st.VersionLocations["77"] = "https://owner.example/pack"
		st.Settings.Preferred["en"] = 4
		st.NextID = 5
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	servers, _ := s.Servers(ctx)
	var export Request
	command(t, s, "2001", "export-owned", func(st *State, tx *sql.Tx) (any, error) {
		var e error
		export, e = s.DataRequest(ctx, tx, st, "2001", "export", 0, servers)
		return cleanRequest(export), e
	})
	var data struct {
		Owned []registry.Server `json:"owned_servers"`
	}
	if e = json.Unmarshal(export.Export, &data); e != nil || len(data.Owned) != 1 || data.Owned[0].ID != 4 {
		t.Fatal("owned row missing", e)
	}
	command(t, s, "2001", "delete-owned", func(st *State, tx *sql.Tx) (any, error) {
		r, e := s.DataRequest(ctx, tx, st, "2001", "deletion", v.PVID, servers)
		return cleanRequest(r), e
	})
	if _, err := s.Complete(ctx, Attempt{}, DiscordUser{ID: "2001"}); err == nil {
		t.Fatal("account recreated before erasure finished")
	}
	allowed, e := s.OwnerAvailable(ctx, "2001")
	if e != nil || allowed {
		t.Fatal("pending owner remained available", e)
	}
	if e = runDeletionJobs(ctx, s); e != nil {
		t.Fatal(e)
	}
	after, _ := s.Registry.Repo.Read(ctx)
	row := after.Servers[4]
	if !row.Erased || !row.Disabled || row.ID != 4 || row.Owner != "" || row.PublicURL != "" || len(row.ContactHistory) != 0 || len(row.Localizations) != 0 || after.NextID != 5 {
		t.Fatal("owned server not anonymized", row)
	}
	if _, ok := after.Settings.Preferred["en"]; ok {
		t.Fatal("preference retained")
	}
	if after.VersionLocations["77"] != "" {
		t.Fatal("identifiable resource location retained")
	}
	if after.Roles["2001"] != "" {
		t.Fatal("identifying principal retained")
	}
	if e = s.Registry.EraseOwner(ctx, "2001"); e != nil {
		t.Fatal("erasure retry failed", e)
	}
}

func TestLastPlatformOwnerNeedsTransferBeforeDeletion(t *testing.T) {
	s := fixture(t)
	if e := s.Registry.CanEraseOwner(context.Background(), "1001"); e == nil {
		t.Fatal("last owner can erase itself")
	}
}

func TestOwnerDeletionDisablesUntilManualEnable(t *testing.T) {
	s := fixture(t)
	s.DeletionGrace = 7 * 24 * time.Hour
	s.Registry.OwnerAvailable = s.OwnerAvailable
	ctx := context.Background()
	v := link(t, s, "2001")
	if err := s.Registry.Repo.System(ctx, func(st *registry.State) error {
		st.Roles["2001"] = registry.ServerOwner
		for id, owner := range map[int32]string{1: "2001", 2: "2001", 3: "1001"} {
			st.Servers[id] = registry.Server{ID: id, Owner: owner, Fields: registry.Fields{Languages: []string{"en"}}}
		}
		st.NextID = 4
		id := int32(1)
		st.Settings.Fallback = &id
		st.Settings.Preferred["en"] = 2
		st.Settings.ServerOrder["en"] = []int32{1, 2, 3}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	servers, _ := s.Servers(ctx)
	if err := s.change(ctx, func(st *State, tx *sql.Tx) error {
		_, err := s.DataRequest(ctx, tx, st, "2001", "deletion", v.PVID, servers)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	check := func() registry.State {
		t.Helper()
		st, err := s.Servers(ctx)
		if err != nil || !st.Servers[1].Disabled || !st.Servers[2].Disabled || st.Servers[1].Owner != "2001" || st.Servers[3].Disabled || st.Settings.Fallback != nil || len(st.Settings.Preferred) != 0 || len(st.Settings.ServerOrder["en"]) != 1 || st.Settings.ServerOrder["en"][0] != 3 {
			t.Fatal("incorrect world disable or routing", err)
		}
		return st
	}
	st := check()
	c := registry.Command{Actor: "1001", Action: "server.enable", Key: "enable", Target: "1", Now: s.now(), Expected: st.Revision}
	if _, err := s.Registry.SetDisabled(ctx, c, 1, false); err == nil {
		t.Fatal("admin enabled during deletion")
	}
	c.Action = "server.transfer"
	c.Target = "3"
	if _, err := s.Registry.Transfer(ctx, c, 3, "2001"); err == nil {
		t.Fatal("transfer to pending owner")
	}
	// Simulate a pre-upgrade registry with a scheduled request.
	if err := s.Registry.Repo.System(ctx, func(st *registry.State) error {
		v := st.Servers[1]
		v.Disabled = false
		st.Servers[1] = v
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.DisablePendingWorlds(ctx); err != nil {
		t.Fatal(err)
	}
	st = check()
	if err := s.change(ctx, func(st *State, tx *sql.Tx) error { return s.cancelDeletion(ctx, tx, st, "2001", "") }); err != nil {
		t.Fatal(err)
	}
	check()
	c.Action = "server.enable"
	c.Target = "1"
	c.Expected = st.Revision
	if _, err := s.Registry.SetDisabled(ctx, c, 1, false); err != nil {
		t.Fatal(err)
	}
	after, _ := s.Servers(ctx)
	if after.Servers[1].Disabled || !after.Servers[2].Disabled {
		t.Fatal("manual enable scope")
	}
}
