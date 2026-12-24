// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

var errWorldUnavailable = errors.New("world_unavailable")

// ColdWorld resolves the native client's unselected Login after credential
// verification. The caller still performs normal admission and OTP rotation.
func (s *Service) ColdWorld(ctx context.Context, pvid uint32, language string) (int32, error) {
	var id int32
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		players, e := s.linkedTx(ctx, tx)
		if e != nil {
			return e
		}
		for _, v := range players.Links {
			if v.PVID == pvid && v.PreferredWorld != nil {
				id = *v.PreferredWorld
				return nil
			}
		}
		e = tx.QueryRowContext(ctx, "SELECT server_id FROM account_visits WHERE pvid=? ORDER BY last_at DESC, server_id ASC LIMIT 1", pvid).Scan(&id)
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		return e
	})
	if err != nil || id != 0 {
		return id, err
	}
	if !registry.Language(language) {
		language = "en"
	}
	catalog, _, err := s.Registry.Catalog(ctx, language)
	if err != nil {
		return 0, err
	}
	if catalog.Recommended != nil {
		return *catalog.Recommended, nil
	}
	return 0, nil
}

type worldPreference struct {
	ID *int32 `json:"server_id"`
}

// A missing field must never be interpreted as an intentional reset.
func parseWorldPreference(body []byte) (worldPreference, error) {
	var fields map[string]json.RawMessage
	var pref worldPreference
	if json.Unmarshal(body, &fields) != nil || len(fields) != 1 || fields["server_id"] == nil || json.Unmarshal(body, &pref) != nil || (pref.ID != nil && *pref.ID <= 0) {
		return worldPreference{}, errors.New("invalid_world_preference")
	}
	return pref, nil
}
