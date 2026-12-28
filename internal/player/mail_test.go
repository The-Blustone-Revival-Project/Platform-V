// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/mailbox"
	"blustone-platformv/internal/registry"
	"fmt"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestMailPublisherBoundaries(t *testing.T) {
	s := fixture(t)
	h := configureTestValidator(t, s, true)
	s.Mail = &mailbox.Service{Store: s.Store, App: "_SR"}
	u, err := (accounts.Service{Repo: s.Store}).Register(accounts.WithServerSelection(t.Context(), 4), "_SR")
	if err != nil {
		t.Fatal(err)
	}
	const platform = "spiffe://blustone.local/publisher"
	h.Identities[platform] = []string{"platform_mail"}
	mux := registry.Handler{Identities: h.Identities, Validation: h}
	submit := func(identity, path, extra string, want int) {
		t.Helper()
		req := trustedRequest("POST", "", fmt.Sprintf(`{"pvid":%d,"event_id":"launch","content":"hello"%s}`, u.Account.PVID, extra), "")
		req.URL.Path = "/internal/" + path + "/v1/mail"
		uri, _ := url.Parse(identity)
		req.TLS.PeerCertificates[0].URIs = []*url.URL{uri}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", identity, path, w.Code, w.Body.String())
		}
	}
	submit(testGameIdentity, "platform", "", 403)
	submit(platform, "accounts", "", 403)
	submit(testGameIdentity, "accounts", `,"world_id":7`, 400)
	submit(testGameIdentity, "accounts", `,"attachment":{"description":"Fuel","item_list":[{"code":"AP1","quantity":1}]}`, 400)
	submit(testGameIdentity, "accounts", "", 202)
	submit(platform, "platform", "", 202)
	rows, err := s.Mail.Native(t.Context(), u.Account.PVID, u.OTP, "GetUnreadCount", nil)
	if err != nil || rows["unread_count"] != 2 {
		t.Fatal(rows, err)
	}
}
