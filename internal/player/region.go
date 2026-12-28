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
func (s *Service) supplyTimeSetting(ctx context.Context, st *State, tx *sql.Tx, actor string, body []byte) (any, error) {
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
	if p != old {
		if err := p.Save(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	return zoneView(id, p, now), nil
}

var errCountryChanged = errors.New("country_changed")
var errCountryLocked = errors.New("country_change_used")

type countryChoice struct {
	Expected json.RawMessage `json:"expected_country_code"`
	Country  string          `json:"country_code"`
}

func countryView(p region.Profile) map[string]any {
	left := 1
	if p.Changed {
		left = 0
	}
	return map[string]any{"country_code": flagCode(p), "country_changes_remaining": left}
}

// An explicit null means the player saw the neutral flag. Check within the
// browser transaction so an old preview cannot spend the player's last change.
func (s *Service) chooseCountry(ctx context.Context, tx *sql.Tx, id uint32, choice countryChoice) (any, error) {
	var expected string
	if !region.Supported(choice.Country) || json.Unmarshal(choice.Expected, &expected) != nil || (string(choice.Expected) != "null" && !region.Supported(expected)) {
		return nil, errBrowserInput
	}
	p, err := region.Load(ctx, tx, id, s.now())
	if err != nil {
		return nil, err
	}
	if expected != p.Country {
		return nil, errCountryChanged
	}
	if choice.Country != p.Country {
		if p.Changed {
			return nil, errCountryLocked
		}
		p.Changed = p.Country != ""
		p.Country = choice.Country
		if err := p.Save(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	return countryView(p), nil
}
