// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRemovedPlayerRoutesPreserveSupportedRequestAccess(t *testing.T) {
	s := fixture(t)
	v := link(t, s, "2001")
	link(t, s, "2002")
	h := Handler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage", "nickname_approve"}}}
	call := func(method, path, body, actor, key string) *httptest.ResponseRecorder {
		t.Helper()
		r := trustedRequest(method, path, body, actor)
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	before, e := s.Store.Lookup(context.Background(), v.PVID)
	if e != nil {
		t.Fatal(e)
	}
	if w := call("PUT", "me/display-name", `{"display_name":"Removed Alias"}`, "2001", "removed_alias"); w.Code != 404 {
		t.Fatal(w.Code, w.Body.String())
	}
	after, e := s.Store.Lookup(context.Background(), v.PVID)
	if e != nil || after.Account.Nickname != before.Account.Nickname {
		t.Fatal("retired alias renamed account", e)
	}
	// The POST method on the same collection path is intentionally retained.
	created := call("POST", "me/requests", `{"kind":"export"}`, "2001", "export_after_removal")
	if created.Code != 200 {
		t.Fatal(created.Code, created.Body.String())
	}
	var response struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if e = json.Unmarshal(created.Body.Bytes(), &response); e != nil || response.Data.ID == "" {
		t.Fatal("missing request", e)
	}
	if w := call("GET", "me/requests", "", "2001", ""); w.Code != 404 || strings.Contains(w.Body.String(), response.Data.ID) {
		t.Fatal("request listing still exposed", w.Code, w.Body.String())
	}
	path := "me/requests/" + response.Data.ID
	if w := call("GET", path, "", "2001", ""); w.Code != 200 {
		t.Fatal("individual request removed", w.Code, w.Body.String())
	}
	if w := call("GET", path+"/export", "", "2001", ""); w.Code != 202 {
		t.Fatal("normal export removed", w.Code, w.Body.String())
	}
	if w := call("GET", path, "", "2002", ""); w.Code != 404 {
		t.Fatal("cross-owner request access", w.Code)
	}
}
