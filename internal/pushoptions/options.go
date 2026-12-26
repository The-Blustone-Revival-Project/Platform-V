// SPDX-License-Identifier: GPL-3.0-only
// Package pushoptions stores the native game's preferences, not device tokens
// or notification jobs. These choices are independent of PV account notices.
package pushoptions

import (
	"blustone-platformv/internal/accounts"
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

// Preferences stays in the encrypted account row. Legacy arrays become the
// inherited defaults, including the old gameplay-only mute.
type Preferences struct {
	Options []Option           `json:"options"`
	Worlds  map[int32][]Option `json:"world_overrides"`
	Global  bool               `json:"global_do_not_disturb"`
}

func Load(ctx context.Context, store *storage.SQLite, tx *sql.Tx, id uint32) (Preferences, error) {
	p := Preferences{Options: defaults(), Worlds: make(map[int32][]Option)}
	raw, err := store.ReadGamePreferencesTx(ctx, tx, id)
	if err != nil || len(raw) == 0 {
		return p, err
	}
	if raw[0] == '[' {
		p.Options, err = Parse(raw)
	} else {
		err = json.Unmarshal(raw, &p)
	}
	if err != nil || len(p.Options) != len(ids) || p.Worlds == nil {
		return p, fmt.Errorf("invalid stored game preferences")
	}
	return p, nil
}

func (p Preferences) Save(ctx context.Context, store *storage.SQLite, tx *sql.Tx, id uint32) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return store.WriteGamePreferencesTx(ctx, tx, id, raw)
}

func apply(rows, patch []Option) {
	for _, v := range patch {
		for i := range rows {
			if rows[i].ID == v.ID {
				rows[i].Active = v.Active
			}
		}
	}
}
func (p Preferences) ForWorld(world int32) []Option {
	rows := slices.Clone(p.Options)
	apply(rows, p.Worlds[world])
	return rows
}

// Only explicit differences override the account defaults. Resetting a world
// to its defaults makes future default changes apply there again.
func (p *Preferences) Patch(world int32, patch []Option) error {
	raw, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	if _, err = Parse(raw); err != nil || world < 0 {
		return ErrInput
	}
	if world == 0 {
		apply(p.Options, patch)
		return nil
	}
	// A default may have changed since the last edit. Only reconsider the
	// fields in this patch so an unrelated edit cannot erase a prior mute.
	overrides := p.Worlds[world]
	for _, v := range patch {
		overrides = slices.DeleteFunc(overrides, func(old Option) bool { return old.ID == v.ID })
		if !slices.Contains(p.Options, v) {
			overrides = append(overrides, v)
		}
	}
	if len(overrides) == 0 {
		delete(p.Worlds, world)
	} else {
		p.Worlds[world] = overrides
	}
	return nil
}

// A credential issued before the world binding migration requires a new login.
// Never guess from visit history, the preferred world or client form fields.
func Native(ctx context.Context, store *storage.SQLite, app string, id uint32, otp string, patch []Option, writing bool, now time.Time) ([]Option, error) {
	var rows []Option
	err := store.Transaction(ctx, func(tx *sql.Tx) error {
		if _, err := store.VerifyOTPTx(ctx, tx, app, id, otp, now); err != nil {
			return err
		}
		var world int32
		if err := tx.QueryRowContext(ctx, "SELECT world_id FROM game_sessions WHERE pvid=? AND app_code=?", id, app).Scan(&world); err != nil {
			return err
		}
		if world <= 0 {
			return accounts.ErrCredentials
		}
		p, err := Load(ctx, store, tx, id)
		if err != nil {
			return err
		}
		if writing && len(patch) > 0 {
			if err = p.Patch(world, patch); err != nil {
				return err
			}
			if err = p.Save(ctx, store, tx, id); err != nil {
				return err
			}
		}
		rows = p.ForWorld(world)
		return nil
	})
	return rows, err
}
