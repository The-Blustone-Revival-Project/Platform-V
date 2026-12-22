// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"testing"
)

func TestBrowserExportNicknameProvenance(t *testing.T) {
	s := fixture(t)
	v := link(t, s, "2001")
	ctx := context.Background()
	approval := `{"decision_id":"test-decision","model":"test-model","policy_version":"v1"}`
	command(t, s, "2001", "assign-export-name", func(st *State, tx *sql.Tx) (any, error) {
		return nil, s.Store.AssignNicknameTx(ctx, tx, v.PVID, "MoonRider", false, "natara", approval, s.now())
	})
	err := s.change(ctx, func(st *State, tx *sql.Tx) error {
		raw, err := s.pvBrowserExport(ctx, tx, st, v.PVID)
		if err != nil {
			return err
		}
		var envelope struct {
			Payload json.RawMessage `json:"payload"`
		}
		if err = json.Unmarshal(raw, &envelope); err != nil {
			return err
		}
		var doc struct {
			Confirmed  bool `json:"nickname_confirmed"`
			Assignment struct {
				Key      string            `json:"normalized_key"`
				At       *string           `json:"confirmed_at"`
				Source   string            `json:"source"`
				Approval map[string]string `json:"approval"`
			} `json:"nickname_assignment"`
		}
		if err = json.Unmarshal(envelope.Payload, &doc); err != nil {
			return err
		}
		if !doc.Confirmed || doc.Assignment.Key != "moonrider" || doc.Assignment.At == nil || doc.Assignment.Source != "natara" || doc.Assignment.Approval["decision_id"] != "test-decision" {
			t.Fatalf("missing assignment metadata: %+v", doc)
		}
		for _, key := range []string{`"otp":`, `"vs_token":`, `"credential":`, `"csrf_token":`} {
			if bytes.Contains(raw, []byte(key)) {
				t.Errorf("credential field exported: %s", key)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
