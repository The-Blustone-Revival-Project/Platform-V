// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

func TestWorldLinksOwnershipPatchAndErasure(t *testing.T) {
	f := setup(t)
	f.role("2002")
	f.role("3003")
	fields := fields(1, "en")
	fields.WebLinks = WebLinks{"notice": "https://world.example/{locale}/news?q=events#today", "customer_service": "http://world.example/support"}
	id := f.create("2002", fields)
	path := fmt.Sprintf("servers/%d", id)
	f.expect("3003", "PATCH", path, map[string]any{"web_links": map[string]string{"notice": "https://other.example"}}, 403)
	f.change("2002", "PATCH", path, map[string]any{"web_links": map[string]any{"tip": "https://world.example/guides", "customer_service": nil}})
	w := f.call("2002", "GET", path, nil, "", 0)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var out struct {
		Data struct {
			Server Server `json:"server"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	links := out.Data.Server.WebLinks
	if links["notice"] != fields.WebLinks["notice"] || links["tip"] != "https://world.example/guides" || links["customer_service"] != "" {
		t.Fatal(links)
	}
	for _, body := range []string{`{"web_links":{"rules_privacy":"https://bad.example"}}`, `{"web_links":{"email_login":null}}`, `{"web_links":{"notice":"javascript:alert(1)"}}`, `{"web_links":{"notice":"https://user:pass@world.example"}}`, `{"web_links":{"notice":""}}`, `{"web_links":null}`} {
		f.expect("2002", "PATCH", path, body, 422)
	}
	if err := f.service.EraseOwner(context.Background(), "2002"); err != nil {
		t.Fatal(err)
	}
	if len(f.state().Servers[id].WebLinks) != 0 {
		t.Fatal("erasure retained world URLs")
	}
}
