// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func (f *fixture) configureAgreement() OperatorAgreement {
	f.t.Helper()
	a := OperatorAgreement{"https://platform.example/policies/operator-v1.html", "1", strings.Repeat("a", 64)}
	settings := f.state().Settings
	settings.OperatorAgreement = &a
	f.change("1001", "PUT", "settings", settings)
	return a
}
func (f *fixture) acceptAgreement(actor string, id int32, a OperatorAgreement) {
	f.t.Helper()
	f.change(actor, "PUT", fmt.Sprintf("servers/%d/operator-agreement", id), map[string]any{"version": a.Version, "sha256": a.SHA256, "accepted": true})
}

func TestAgreementGateOwnerVersionAndPersistence(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.role("2002")
	f.role("3003")
	id := f.create("2002", fields(1, "en"))
	path := fmt.Sprintf("servers/%d/operator-agreement", id)
	for i := 0; i < 2; i++ {
		if err := f.service.HealthResult(ctx, id, f.state().Servers[id].Health.Generation, true, f.now); err != nil {
			t.Fatal(err)
		}
	}
	available := func(want bool) {
		t.Helper()
		_, got, e := f.service.Resolve(ctx, id)
		if e != nil || got != want {
			t.Fatalf("available=%v want=%v error=%v", got, want, e)
		}
		c, _, e := f.service.Catalog(ctx, "en")
		if e != nil || len(c.Rows) != 1 || (c.Rows[0].State != 5) != want {
			t.Fatalf("catalog bypass: %+v %v", c, e)
		}
	}
	available(false)
	f.expect("2002", "PUT", path, map[string]any{"accepted": true, "version": "1", "sha256": strings.Repeat("a", 64)}, 503)
	a := f.configureAgreement()
	available(false)
	f.expect("1001", "PUT", path, map[string]any{"accepted": true, "version": a.Version, "sha256": a.SHA256}, 403)
	f.expect("3003", "PUT", path, map[string]any{"accepted": true, "version": a.Version, "sha256": a.SHA256}, 403)
	f.expect("2002", "PUT", path, map[string]any{"accepted": false, "version": a.Version, "sha256": a.SHA256}, 422)
	f.expect("2002", "PUT", path, map[string]any{"accepted": true, "version": "old", "sha256": a.SHA256}, 409)
	rev := f.state().Revision
	body := map[string]any{"accepted": true, "version": a.Version, "sha256": a.SHA256}
	first := f.call("2002", "PUT", path, body, "accept-once", rev)
	retry := f.call("2002", "PUT", path, body, "accept-once", rev)
	if first.Code != 200 || retry.Code != 200 || retry.Header().Get("Idempotency-Replayed") != "true" || first.Body.String() != retry.Body.String() {
		t.Fatal(first.Body.String(), retry.Body.String())
	}
	available(true)
	// Read independently from durable SQLite state, not an in-memory receipt.
	receipt := f.state().Servers[id].AgreementAcceptance
	if receipt == nil || receipt.Owner != "2002" || receipt.OperatorAgreement != a || !receipt.AcceptedAt.Equal(f.now) {
		t.Fatal(receipt)
	}
	settings := f.state().Settings
	changed := a
	changed.SHA256 = strings.Repeat("b", 64)
	settings.OperatorAgreement = &changed
	f.change("1001", "PUT", "settings", settings)
	available(false)
	f.acceptAgreement("2002", id, changed)
	available(true)
	f.change("1001", "PUT", fmt.Sprintf("servers/%d/owner", id), map[string]string{"discord_user_id": "3003"})
	available(false)
	if f.state().Servers[id].AgreementAcceptance != nil {
		t.Fatal("transfer retained old acceptance")
	}
	f.acceptAgreement("3003", id, changed)
	available(true)
	f.change("3003", "PUT", fmt.Sprintf("servers/%d/maintenance", id), map[string]bool{"enabled": true})
	available(false)
}

func TestAgreementReadScopesAndValidation(t *testing.T) {
	f := setup(t)
	unauthenticated := httptest.NewRecorder()
	f.handler.ServeHTTP(unauthenticated, httptest.NewRequest("GET", "https://accounts/internal/natara/v1/operator-agreement", nil))
	if unauthenticated.Code != 403 {
		t.Fatal("agreement metadata bypassed mTLS authentication")
	}
	f.expect("", "GET", "operator-agreement", nil, 503)
	a := f.configureAgreement()
	w := f.call("", "GET", "operator-agreement", nil, "", 0)
	if w.Code != 200 || !strings.Contains(w.Body.String(), a.SHA256) {
		t.Fatal(w.Body.String())
	}
	f.expect("", "GET", "operator-agreement?language=en", nil, 400)
	for _, invalid := range []OperatorAgreement{{"http://platform.example", "1", a.SHA256}, {a.URL, "", a.SHA256}, {a.URL, "1", "abc"}} {
		settings := f.state().Settings
		settings.OperatorAgreement = &invalid
		f.expect("1001", "PUT", "settings", settings, 422)
	}
}
