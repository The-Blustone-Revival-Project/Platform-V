// SPDX-License-Identifier: GPL-3.0-only
// Package pushoptions stores the native game's preferences, not device tokens
// or notification jobs. These choices are independent of PV account notices.
package pushoptions

import (
	"blustone-platformv/internal/registry"
	"blustone-platformv/internal/storage"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

var ErrInput = errors.New("invalid game notification preferences")
var ids = []string{"do_not_disturb", "temple_detect", "hot_deal", "time_limit_event", "friend_request", "msg_receive", "gvg_register", "gvg_defense", "gvg_offense", "gvg_result"}

func IDs() []string { return slices.Clone(ids) }

type Option struct {
	ID     string `json:"id"`
	Active int    `json:"is_active"`
}

func defaults() []Option {
	rows := make([]Option, len(ids))
	for i, id := range ids {
		rows[i] = Option{ID: id}
	}
	return rows
}

// The native empty option list serializes as null. Treat null/[] as an empty patch,
// not a request to reset every category. Missing/duplicate IDs or flags fail.
func Parse(raw []byte) ([]Option, error) {
	var rows []map[string]json.RawMessage
	if len(raw) > 4096 || !registry.ValidJSON(append(append([]byte(`{"options":`), raw...), '}')) || json.Unmarshal(raw, &rows) != nil || len(rows) > len(ids) {
		return nil, ErrInput
	}
	result := make([]Option, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		var id string
		var active int
		if len(row) != 2 || json.Unmarshal(row["id"], &id) != nil || !slices.Contains(ids, id) || seen[id] {
			return nil, ErrInput
		}
		// Exact integer wire values only; JSON null must not silently become zero.
		if string(row["is_active"]) != "0" && string(row["is_active"]) != "1" {
			return nil, ErrInput
		}
		if json.Unmarshal(row["is_active"], &active) != nil {
			return nil, ErrInput
		}
		seen[id] = true
		result = append(result, Option{id, active})
	}
	return result, nil
}
func ReadTx(ctx context.Context, store *storage.SQLite, tx *sql.Tx, id uint32) ([]Option, error) {
	raw, err := store.ReadGamePreferencesTx(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return defaults(), nil
	}
	rows, err := Parse(raw)
	if err != nil || len(rows) != len(ids) {
		return nil, fmt.Errorf("invalid stored game preferences")
	}
	return rows, nil
}
func UpdateTx(ctx context.Context, store *storage.SQLite, tx *sql.Tx, id uint32, patch []Option) ([]Option, error) {
	// Validate typed callers too; neither HTTP surface can bypass the shared rules.
	raw, err := json.Marshal(patch)
	if err != nil {
		return nil, err
	}
	patch, err = Parse(raw)
	if err != nil {
		return nil, err
	}
	rows, err := ReadTx(ctx, store, tx, id)
	if err != nil {
		return nil, err
	}
	changed := false
	for _, p := range patch {
		for i := range rows {
			if rows[i].ID == p.ID && rows[i].Active != p.Active {
				rows[i].Active = p.Active
				changed = true
			}
		}
	}
	if changed {
		raw, err = json.Marshal(rows)
		if err != nil {
			return nil, err
		}
		if err = store.WriteGamePreferencesTx(ctx, tx, id, raw); err != nil {
			return nil, err
		}
	}
	return rows, nil
}

// Verification and update commit atomically with OTP/freeze/deletion checks.
func Native(ctx context.Context, store *storage.SQLite, app string, id uint32, otp string, patch []Option, writing bool, now time.Time) ([]Option, error) {
	var rows []Option
	err := store.Transaction(ctx, func(tx *sql.Tx) error {
		if _, err := store.VerifyOTPTx(ctx, tx, app, id, otp, now); err != nil {
			return err
		}
		var err error
		if writing {
			rows, err = UpdateTx(ctx, store, tx, id, patch)
		} else {
			rows, err = ReadTx(ctx, store, tx, id)
		}
		return err
	})
	return rows, err
}
