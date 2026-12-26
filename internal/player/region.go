// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/region"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// null is a real precondition: a login may have seeded the profile between
// showing the first-selection prompt and the player's confirmation.
type countryChoice struct {
	PVID     uint32          `json:"confirm_pvid"`
	Expected json.RawMessage `json:"expected_country_code"`
	Country  string          `json:"country_code"`
}
type zoneChoice struct {
	PVID     uint32          `json:"confirm_pvid"`
	Revision *int64          `json:"revision"`
	Mode     string          `json:"mode"`
	Offset   json.RawMessage `json:"offset_minutes"`
}

func flagCode(p region.Profile) any {
	if p.Country == "" {
		return nil
	}
	return p.Country
}

func countryView(id uint32, p region.Profile, choices bool) map[string]any {
	left := 1
	if p.Changed {
		left = 0
	}
	out := map[string]any{"pvid": id, "country_code": flagCode(p), "changes_remaining": left}
	if choices {
		out["supported_country_codes"] = region.Codes()
	}
	return out
}

func zoneView(id uint32, p region.Profile, now time.Time) map[string]any {
	out := map[string]any{
		"pvid": id, "country_code": flagCode(p), "mode": p.Mode, "revision": p.Revision,
		"now_utc": now.Unix(), "offset_minutes": nil, "pending_offset_minutes": nil,
		"effective_at_utc": nil, "next_transition_utc": nil, "next_offset_minutes": nil,
	}
	if p.Active.Offset.Valid {
		out["offset_minutes"] = p.Active.Offset.V
	}
	next := p.Active
	if p.Pending.Offset.Valid {
		out["pending_offset_minutes"] = p.Pending.Offset.V
		out["effective_at_utc"] = p.Effective
		if next.ChangeAt == 0 || next.ChangeAt >= p.Effective {
			next = p.Pending
		}
	}
	if next.ChangeAt != 0 {
		out["next_transition_utc"] = next.ChangeAt
		out["next_offset_minutes"] = next.After
	}
	return out
}

// Called inside the same transaction as the account link and command receipt.
// An absent body is used only for GET.
func (s *Service) regionalSetting(ctx context.Context, st *State, tx *sql.Tx, actor, path string, body []byte) (any, error) {
	v, ok := st.Links[actor]
	if !ok {
		return nil, ErrNotLinked
	}
	now := s.now()
	id := v.PVID
	p, err := region.Load(ctx, tx, id, now)
	if err != nil {
		return nil, err
	}
	old := p
	if path == "me/country" {
		if body == nil {
			return countryView(id, p, true), nil
		}
		var choice countryChoice
		var expected string
		if !json.Valid(body) || decode(body, &choice) != nil || choice.PVID == 0 || !region.Supported(choice.Country) ||
			json.Unmarshal(choice.Expected, &expected) != nil || (string(choice.Expected) != "null" && !region.Supported(expected)) {
			return nil, errors.New("invalid_country")
		}
		if choice.PVID != id || expected != p.Country {
			return nil, errors.New("country_changed")
		}
		if choice.Country != p.Country {
			if p.Changed {
				return nil, errors.New("country_change_used")
			}
			p.Changed = p.Country != ""
			p.Country = choice.Country
		}
	} else {
		if body == nil {
			return zoneView(id, p, now), nil
		}
		var choice zoneChoice
		var minutes *int
		if !json.Valid(body) || decode(body, &choice) != nil || choice.PVID == 0 || choice.Revision == nil || *choice.Revision < 0 {
			return nil, errors.New("invalid_time_zone")
		}
		switch choice.Mode {
		case "automatic":
			if choice.Offset != nil {
				return nil, errors.New("invalid_time_zone")
			}
		case "manual":
			if json.Unmarshal(choice.Offset, &minutes) != nil || minutes == nil || !region.ValidOffset(*minutes) {
				return nil, errors.New("invalid_time_zone")
			}
		default:
			return nil, errors.New("invalid_time_zone")
		}
		if choice.PVID != id || *choice.Revision != p.Revision {
			return nil, errors.New("time_zone_changed")
		}
		if choice.Mode == "manual" {
			p.Manual(*minutes, now)
		} else {
			p.Automatic(now)
		}
	}
	if p != old {
		if err := p.Save(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	if path == "me/country" {
		return countryView(id, p, false), nil
	}
	return zoneView(id, p, now), nil
}
