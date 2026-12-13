// SPDX-License-Identifier: GPL-3.0-only
package player

import (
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
	ctx := context.Background()
	v, e := s.Complete(ctx, Attempt{}, DiscordUser{ID: "2001", Username: "discord-user", GlobalName: "Discord Display"})
	if e != nil {
		t.Fatal(e)
	}
	login, e := s.Accounts.Authenticate(ctx, "_SR", v.PVID, v.Token)
	if e != nil {
		t.Fatal(e)
	}
	_ = s.change(ctx, func(st *State, _ *sql.Tx) error {
		identity := st.Links["2001"]
		identity.Photo = strings.Repeat("a", 43) + ".png"
		st.Links["2001"] = identity
		return nil
	})
	h := Validator{Service: s, Identities: registry.Identities{"spiffe://blustone.local/game/classic": {"validate"}, "spiffe://blustone.local/natara": {"manage"}}}
	body, _ := json.Marshal(map[string]any{"pvid": v.PVID, "otp": login.OTP})
	request := trustedRequest("POST", "unused", string(body), "2001")
	request.URL.Path = "/internal/accounts/v1/validate"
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
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Discord Display") || !strings.Contains(w.Body.String(), "/profiles/") || strings.Contains(w.Body.String(), "discord_id") {
		t.Fatal(w.Code, w.Body.String())
	}
	natara := Handler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage"}}}
	rename := trustedRequest("PUT", "me/display-name", `{"display_name":"Chosen Name"}`, "2001")
	w = httptest.NewRecorder()
	natara.ServeHTTP(w, rename)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	result, e := s.Validate(ctx, v.PVID, login.OTP)
	if e != nil || result.DisplayName != "Chosen Name" {
		t.Fatal(result, e)
	}
	// A later Discord login updates the source name but preserves the override.
	_, e = s.Complete(ctx, Attempt{}, DiscordUser{ID: "2001", Username: "new-user", GlobalName: "Changed Discord"})
	if e != nil {
		t.Fatal(e)
	}
	result, _ = s.Validate(ctx, v.PVID, login.OTP)
	if result.DisplayName != "Chosen Name" {
		t.Fatal(result)
	}
	reset := trustedRequest("PUT", "me/display-name", `{"display_name":null}`, "2001")
	reset.Header.Set("Idempotency-Key", "reset")
	w = httptest.NewRecorder()
	natara.ServeHTTP(w, reset)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	result, _ = s.Validate(ctx, v.PVID, login.OTP)
	if result.DisplayName != "Changed Discord" {
		t.Fatal(result)
	}
	command(t, s, "1001", "freeze", func(_ *State, tx *sql.Tx) (any, error) { return nil, s.Freeze(ctx, tx, v.PVID, true, nil) })
	if _, e = s.Validate(ctx, v.PVID, login.OTP); e == nil {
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
		st.Servers[4] = registry.Server{ID: 4, Owner: "2001", Fields: registry.Fields{OwnerEmail: "owner@example.invalid", PublicURL: "https://owner.example", ResourceVersion: 77, ResourceDownloadURL: "https://owner.example/pack", HealthCheckURL: "https://owner.example/ready", Languages: []string{"en"}, Localizations: map[string]registry.Text{"en": {Name: "Owner's world"}}}, CreatedAt: now.Add(-time.Hour), ContactHistory: []registry.ContactRecord{{DiscordID: "2001", Email: "owner@example.invalid", At: now}}}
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
	if e = s.CompleteDeletions(ctx); e != nil {
		t.Fatal(e)
	}
	after, _ := s.Registry.Repo.Read(ctx)
	row := after.Servers[4]
	if !row.Erased || !row.Disabled || row.ID != 4 || row.Owner != "" || row.OwnerEmail != "" || row.PublicURL != "" || len(row.ContactHistory) != 0 || len(row.Localizations) != 0 || after.NextID != 5 {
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

func TestNotificationTemplatesArePVIDOnlyAndPreserveLogPolicy(t *testing.T) {
	for _, kind := range []string{"export", "deletion"} {
		plain, html, e := RenderNotification(Mail{Kind: kind, PVID: 123456, ServerID: 4, RequestID: "request-fixture"}, "support@example.invalid")
		if e != nil {
			t.Fatal(e)
		}
		for _, body := range []string{string(plain), string(html)} {
			if !strings.Contains(body, "123456") || !strings.Contains(body, "retention policy") || !strings.Contains(body, "request-fixture") {
				t.Fatal("missing notification content")
			}
		}
	}
	_, _, e := RenderNotification(Mail{Kind: "other"}, "")
	if e == nil {
		t.Fatal("unsupported request kind rendered")
	}
}
