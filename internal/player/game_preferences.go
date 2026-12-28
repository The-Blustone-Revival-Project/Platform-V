// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/pushoptions"
	"context"
	"database/sql"
)

func gamePreferenceView(ctx context.Context, tx *sql.Tx, id uint32, p pushoptions.Preferences) (any, error) {
	rows, err := tx.QueryContext(ctx, "SELECT server_id FROM account_visits WHERE pvid=? ORDER BY last_at DESC,server_id", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	worlds := []int32{}
	for rows.Next() {
		var world int32
		if err = rows.Scan(&world); err != nil {
			return nil, err
		}
		worlds = append(worlds, world)
	}
	return map[string]any{"options": p.Options, "world_overrides": p.Worlds, "visited_server_ids": worlds, "global_do_not_disturb": p.Global, "discord_linked": true, "delivery_implemented": true}, rows.Err()
}

// Cancel existing work too. A delayed duplicate failure cannot re-mute a
// player who subsequently chose to receive messages again.
func cancelPersonal(st *noticeState, actor string) {
	for id, n := range st.Events {
		if n.Recipient == actor && n.Kind != supportKind {
			n.Status = "cancelled"
			st.Events[id] = n
		}
	}
}

// The worker supplies only an opaque notice ID. Resolve the account from PV's
// own current outbox and link, never an actor or PVID supplied by the worker.
func (s *Service) dmUnavailable(ctx context.Context, id string) (map[string]any, error) {
	applied := false
	err := s.noticeChange(ctx, func(st *noticeState, tx *sql.Tx) error {
		n, ok := st.Events[id]
		if !ok || (n.Status != "published" && n.Status != "publishing") || !s.now().Before(n.Expires) {
			return nil
		}
		state, err := s.linkedTx(ctx, tx)
		if err != nil {
			return err
		}
		if link, ok := state.Links[n.Recipient]; !ok || link.PVID != n.PVID {
			return nil
		}
		p, err := pushoptions.Load(ctx, s.Store, tx, n.PVID)
		if err != nil {
			return err
		}
		p.Global = true
		if err = p.Save(ctx, s.Store, tx, n.PVID); err != nil {
			return err
		}
		cancelPersonal(st, n.Recipient)
		applied = true
		return nil
	})
	return map[string]any{"applied": applied}, err
}
