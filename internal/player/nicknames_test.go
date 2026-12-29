// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/nicknames"
	"blustone-platformv/internal/registry"
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNataraApprovalCannotBypassReservationOrUniqueness(t *testing.T) {
	s := fixture(t)
	s.Nicknames = nicknames.New([]string{"bone", "googlebad"}, []string{"Lantern"})
	a := link(t, s, "2001")
	b := link(t, s, "2002")
	h := Handler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage"}}}
	body := `{"nickname":"BoneHunter","approval":{"decision_id":"decision1","model":"natara-model","policy_version":"names-v1"}}`
	post := func(actor, path, method, body, key string) *httptest.ResponseRecorder {
		r := trustedRequest(method, path, body, actor)
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := post("2001", "me/nickname", "PUT", body, "a"); w.Code != 403 {
		t.Fatal(w.Code, w.Body.String())
	}
	h.Identities["spiffe://blustone.local/natara"] = []string{"manage", "nickname_approve"}
	for key, name := range map[string]string{"short": "X", "long": "abcdefghijklm", "space": "Two Names", "open": "X[Y", "close": "Snow］"} {
		if w := post("2001", "me/nickname", "PUT", strings.ReplaceAll(body, "BoneHunter", name), key); w.Code != 422 {
			t.Fatal(w.Code, w.Body.String())
		}
		if w := post("2001", "me/nickname/availability", "POST", `{"nickname":"`+name+`"}`, key+"_check"); w.Code != 422 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if w := post("2001", "me/nickname/availability", "POST", `{"nickname":"BoneHunter"}`, "check_normal_filter"); w.Code != 422 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := post("2001", "me/nickname", "PUT", strings.ReplaceAll(body, "BoneHunter", "LANTERN"), "reserved"); w.Code != 422 || !strings.Contains(w.Body.String(), "nickname_reserved") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := post("2001", "me/nickname", "PUT", body, "a"); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := post("2001", "me/nickname", "PUT", body, "a"); w.Code != 200 || w.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := post("2002", "me/nickname", "PUT", strings.ReplaceAll(body, "BoneHunter", "bonehunter"), "b"); w.Code != 409 || !strings.Contains(w.Body.String(), "nickname_taken") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := post("2002", "me/nickname", "PUT", strings.ReplaceAll(body, "BoneHunter", "GoogleBad"), "c"); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	login, e := s.Accounts.Authenticate(accounts.WithServerSelection(context.Background(), 4), "_SR", a.PVID, a.Token)
	if e != nil {
		t.Fatal(e)
	}
	validated, e := s.ResolvePlayerContext(context.Background(), a.PVID, login.OTP, 4, "", true)
	if e != nil || validated.DisplayName != "BoneHunter" {
		t.Fatal(validated, e)
	}
	if got, e := s.Store.ConfirmNickname(context.Background(), "_SR", a.PVID, login.OTP, "BONEHUNTER", s.Nicknames, time.Now()); e != nil || got != "BoneHunter" {
		t.Fatal("own approved-name retry failed", got, e)
	}
	record, e := s.Store.Lookup(context.Background(), b.PVID)
	if e != nil || record.Account.Nickname != "GoogleBad" {
		t.Fatal(record, e)
	}
	if w := post("2001", "me/nickname", "PUT", `{"nickname":null,"approval":{"decision_id":"null","model":"test","policy_version":"v1"}}`, "null"); w.Code != 422 {
		t.Fatal(w.Code, w.Body.String())
	}
}
