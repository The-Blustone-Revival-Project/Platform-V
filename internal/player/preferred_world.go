// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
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
	app := s.requestApp(ctx)
	matches := func(id int32) bool { return s.gameApp(id) == app }
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		players, e := s.linkedTx(ctx, tx)
		if e != nil {
			return e
		}
		for _, v := range players.Links {
			if v.PVID == pvid && v.PreferredWorld != nil && matches(*v.PreferredWorld) {
				id = *v.PreferredWorld
				return nil
			}
		}
		rows, e := tx.QueryContext(ctx, "SELECT server_id FROM account_visits WHERE pvid=? ORDER BY last_at DESC, server_id ASC", pvid)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var candidate int32
			if e = rows.Scan(&candidate); e != nil {
				return e
			}
			if matches(candidate) {
				id = candidate
				break
			}
		}
		return rows.Err()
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
	if len(s.Accounts.GameApps) > 0 {
		catalog = catalog.FilterWorlds(matches)
	}
	if catalog.Recommended != nil {
		return *catalog.Recommended, nil
	}
	return 0, nil
}

func (s *Service) requestApp(ctx context.Context) string {
	if app := accounts.SelectedApp(ctx); s.Accounts.AllowsApp(app) {
		return app
	}
	return s.AccountsApp()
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
