// SPDX-License-Identifier: GPL-3.0-only
package region

import (
	"database/sql"
	"time"
)

// Minutes are signed east of UTC. An unknown offset uses the world's
// fallback and is distinct from a player explicitly selecting UTC.
type Schedule struct {
	Offset   sql.Null[int]
	ChangeAt int64 // UTC instant of the next automatic transition, or zero
	After    int   // minutes in effect from ChangeAt
}

func ValidOffset(minutes int) bool { return minutes >= -12*60 && minutes <= 14*60 }

func fixed(minutes int) Schedule {
	return Schedule{Offset: sql.Null[int]{V: minutes, Valid: true}}
}

// Project the rules while the GeoLite result is available. Nothing in
// the stored schedule identifies the location by name. Each successful
// estimate refreshes the next transition, even if the offset is unchanged.
func automatic(loc *time.Location, now time.Time) Schedule {
	t := now.In(loc)
	_, seconds := t.Zone()
	if seconds%60 != 0 || !ValidOffset(seconds/60) {
		return Schedule{}
	}
	s := fixed(seconds / 60)
	// ZoneBounds can end at a change in abbreviation or a year boundary
	// without any change to the wall clock. Skip those boundaries.
	for range 12 {
		_, end := t.ZoneBounds()
		if end.IsZero() {
			break
		}
		if !end.After(t) {
			// Some extended rules end just short of a leap year's end.
			t = t.Add(24 * time.Hour)
			continue
		}
		_, after := end.Zone()
		if after != seconds {
			if after%60 == 0 && ValidOffset(after/60) {
				s.ChangeAt, s.After = end.Unix(), after/60
			}
			break
		}
		t = end
	}
	return s
}

// Compute effective state on read, including after a restart. No timer
// or database write at the transition itself is required.
func (p *Profile) advance(now time.Time) {
	if p.Effective != 0 && p.Effective <= now.Unix() {
		p.Active, p.Pending, p.Effective = p.Pending, Schedule{}, 0
	}
	if p.Active.ChangeAt != 0 && p.Active.ChangeAt <= now.Unix() {
		p.Active = fixed(p.Active.After)
	}
}

// Resolve a local wall-clock label (represented on the UTC calendar) to
// a real instant. When clocks skip midnight, start at the first valid time.
func (s Schedule) instant(wall int64) int64 {
	at := wall - int64(s.Offset.V)*60
	if s.ChangeAt == 0 || at < s.ChangeAt {
		return at
	}
	return max(s.ChangeAt, wall-int64(s.After)*60)
}

func (s Schedule) midnight(now time.Time) int64 {
	wall := now.Unix() + int64(s.Offset.V)*60
	return s.instant((wall/86400 + 1) * 86400)
}

func (p *Profile) set(mode string, target Schedule, now time.Time, refresh bool) {
	old := *p
	p.Mode = mode
	p.Pending, p.Effective = Schedule{}, 0
	if target.Offset.Valid && target != p.Active {
		if !p.Started || refresh {
			p.Active = target
		} else {
			p.Pending, p.Effective = target, p.Active.midnight(now)
		}
	}
	if old != *p {
		p.Revision++
	}
}

// Manual choices stay fixed, even if the city used by the picker later
// changes its clocks. The existing supply day still finishes as planned.
func (p *Profile) Manual(minutes int, now time.Time) {
	p.set("manual", fixed(minutes), now, false)
}

func (p *Profile) Automatic(now time.Time) {
	if p.Mode != "automatic" {
		p.set("automatic", Schedule{}, now, false)
	}
}

func (p *Profile) Estimate(name string, now time.Time) {
	if p.Mode != "automatic" {
		return
	}
	loc := location(name)
	if loc == nil {
		return
	}
	target := automatic(loc, now)
	if !target.Offset.Valid {
		return
	}
	refresh := p.Active.Offset == target.Offset
	if p.Started && !refresh {
		// The destination itself might change clocks before our current
		// supply day ends. Record the offset valid when the switch takes effect.
		target = automatic(loc, time.Unix(p.Active.midnight(now), 0))
		if !target.Offset.Valid {
			return
		}
	}
	p.set("automatic", target, now, refresh)
}

// The game protocol remains in seconds. Only the gauge offset and
// absolute boundaries for today's four windows go to the world.
type Clock struct {
	Offset int      `json:"offset_seconds"`
	Ends   [5]int64 `json:"boundaries_utc"`
}

func (p Profile) Clock(now time.Time) *Clock {
	p.advance(now)
	s := p.Active
	if !s.Offset.Valid {
		return nil
	}
	c := Clock{Offset: s.Offset.V * 60}
	day := (now.Unix() + int64(c.Offset)) / 86400 * 86400
	for i := range c.Ends {
		c.Ends[i] = s.instant(day + int64(8+4*i)*3600)
	}
	return &c
}
