// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestRetiredPartnerOutcomeRouteIsNotExposed(t *testing.T) {
	h := Handler{Service: fixture(t), Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage"}}}
	r := trustedRequest("PUT", "requests/retired-request/servers/4", `{"status":"reported_completed"}`, "1001")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatalf("retired partner route still exposed: %d", w.Code)
	}
}

func TestRetiredDispatchMetadataIsDiscarded(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	// Upgrade fixture only: these fields belonged to the retired sender. The
	// current model must discard them rather than retain a dormant dispatcher.
	legacy := map[string]any{
		"links": map[string]any{}, "attempts": map[string]any{}, "receipts": map[string]any{},
		"mail":     map[string]any{"old-job": map[string]any{"to": "retired-recipient@example.invalid", "done": false}},
		"requests": map[string]any{"old-request": map[string]any{"id": "old-request", "kind": "export", "created_at": s.now(), "pv_status": "completed", "external": []any{map[string]any{"server_id": 4, "status": "pending", "address": "retired-recipient@example.invalid"}}}},
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Store.Transaction(ctx, func(tx *sql.Tx) error { return s.Store.WriteDocument(ctx, tx, "players-v1", raw) }); err != nil {
		t.Fatal(err)
	}
	if err = s.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		current, err := s.Store.ReadDocument(ctx, tx, "players-v1")
		if err != nil {
			return err
		}
		if bytes.Contains(current, []byte(`"mail"`)) || bytes.Contains(current, []byte("retired-recipient")) {
			t.Fatal("retired dispatch metadata retained")
		}
		var state State
		if err = json.Unmarshal(current, &state); err != nil {
			return err
		}
		if len(state.Requests["old-request"].External) != 0 {
			t.Fatal("old pending partner work remains exposed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
