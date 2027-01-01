// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type worldRecord struct {
	staleLeague bool
	Leaders     map[string][]leaderName `json:"leaders,omitempty"`
	Chat        *chatCounters           `json:"chat,omitempty"`
	World       int32                   `json:"server_id"`
	Name        string                  `json:"name"`
	Honor       bool                    `json:"honor"`
	RankedOn    string                  `json:"ranked_on,omitempty"`
	Top         map[string]int          `json:"top,omitempty"`
	Snapshot    recordBody              `json:"snapshot"` // My Info API field, independent of the queue's projection key.
}
type recordBody struct {
	Names    map[string]string `json:"hunter_names,omitempty"`
	Lifetime recordTotals      `json:"lifetime"`
	Run      recordTotals      `json:"run"`
	Resets   int64             `json:"resets"`
}
type clubRecord struct {
	Rank int    `json:"rank"`
	Date string `json:"date"`
	Team struct {
		Refs  []string `json:"refs"`
		Power int      `json:"power"`
	} `json:"team"`
}
type recordTotals struct {
	Best        *clubRecord       `json:"club_best,omitempty"`
	Counts      map[string]int64  `json:"counts"`
	Hunters     map[string]string `json:"hunters"`
	HunterPulls map[string]int64  `json:"hunter_pulls,omitempty"`
	LastDay     string            `json:"last_day"`
}

var counterName = regexp.MustCompile("^(days|longest|streak|highest_stage|dispatches|mirage_depth|(club|blitz)_(attack|defense)_(wins|losses)|support_(requested|provided)|victories|stages|areas|random|rare|gem_(daily|manda|mileage|rank_[1-5]|type_([1-9]|1[0-2])_[1-3])|recruit_rank_[1-5]|pull_(GC[0-9]{1,3}|daily|event|manda)|invites_(held|week|week_used|best_week)|(fuel|invites|rupees|helium|manda)_(received|used))$")
var hunterRef = regexp.MustCompile("^[a-zA-Z0-9_-]{1,32}$")

func validDay(s string) bool { _, err := time.Parse(time.DateOnly, s); return s == "" || err == nil }
func (b recordBody) valid() bool {
	for ref, name := range b.Names {
		if _, ok := b.Lifetime.Hunters[ref]; !ok || strings.TrimSpace(name) == "" || len(name) > 256 {
			return false
		}
	}
	if b.Resets < 0 || b.Resets > 1e12 {
		return false
	}
	for _, t := range []recordTotals{b.Lifetime, b.Run} {
		if best := t.Best; best != nil {
			if best.Rank < 1 || best.Rank > 2147483647 || best.Date == "" || !validDay(best.Date) || best.Team.Power <= 0 || best.Team.Power > 9e15 || len(best.Team.Refs) < 1 || len(best.Team.Refs) > 5 {
				return false
			}
			seen := map[string]bool{}
			for _, ref := range best.Team.Refs {
				if _, ok := t.Hunters[ref]; !ok || seen[ref] || !hunterRef.MatchString(ref) {
					return false
				}
				seen[ref] = true
			}
		}
		if len(t.HunterPulls) > 1000 {
			return false
		}
		for ref, n := range t.HunterPulls {
			if !hunterRef.MatchString(ref) || n <= 0 || n > 9e15 {
				return false
			}
		}
		if !validDay(t.LastDay) || len(t.Hunters) > 1000 || len(t.Counts) > 150 || t.Counts["rare"] > t.Counts["random"] {
			return false
		}
		for k, v := range t.Counts {
			if !counterName.MatchString(k) || v < 0 || v > 9e15 {
				return false
			}
		}
		for k, d := range t.Hunters {
			if !hunterRef.MatchString(k) || !validDay(d) {
				return false
			}
		}
	}
	return true
}
func (s *Service) ConfigureRecords(list, honor string) error {
	bad := errors.New("invalid statistics world configuration")
	if list == "" && honor == "" {
		return nil
	}
	if s.Privacy == nil {
		return bad
	}
	seen := map[string]bool{}
	for _, raw := range strings.Split(list, ",") {
		n, e := strconv.ParseInt(raw, 10, 32)
		if e != nil || n <= 0 || fmt.Sprint(n) != raw || seen[raw] {
			return bad
		}
		seen[raw] = true
		s.RecordWorlds = append(s.RecordWorlds, int32(n))
		if honor == raw {
			s.HonorWorld = int32(n)
		}
	}
	if honor != "" && !seen[honor] {
		return bad
	}
	return nil
}
func (s *Service) records(ctx context.Context, tx *sql.Tx, id uint32) ([]worldRecord, error) {
	rows, err := tx.QueryContext(ctx, `SELECT w.server_id,w.name,w.body,coalesce(d.day,''),r.badges,c.social,c.guild,c.days,c.best
 FROM world_records w LEFT JOIN chat_stats c ON c.pvid=w.pvid AND c.server_id=w.server_id
 LEFT JOIN ranking_days d ON d.server_id=w.server_id
 LEFT JOIN world_rankings r ON r.server_id=w.server_id AND r.day=d.day AND r.pvid=w.pvid
 WHERE w.pvid=?
 UNION ALL SELECT c.server_id,printf('#%d',c.server_id),'{}','',NULL,c.social,c.guild,c.days,c.best
 FROM chat_stats c WHERE c.pvid=? AND NOT EXISTS(SELECT 1 FROM world_records w WHERE w.pvid=c.pvid AND w.server_id=c.server_id)
 ORDER BY 1`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	week := leagueWeek(s.now())
	var result []worldRecord
	for rows.Next() {
		var r worldRecord
		var data, badges []byte
		var social, guild, days, best sql.NullInt64
		if err = rows.Scan(&r.World, &r.Name, &data, &r.RankedOn, &badges, &social, &guild, &days, &best); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(data, &r.Snapshot); err != nil {
			return nil, err
		}
		r.Snapshot.upgrade()
		r.Snapshot.forLeague(week)
		ranked, err := time.Parse(time.DateOnly, r.RankedOn)
		r.staleLeague = err != nil || leagueWeek(ranked) != week
		if len(badges) > 0 {
			if err = json.Unmarshal(badges, &r.Top); err != nil {
				return nil, err
			}
		}
		for k := range r.Top {
			if unranked(k) || (k == "invites_week_used" && r.staleLeague) {
				delete(r.Top, k)
			}
		}
		if social.Valid {
			r.Chat = &chatCounters{Social: social.Int64, Guild: guild.Int64, Days: days.Int64, Best: best.Int64}
		}
		r.Honor = r.World == s.HonorWorld
		result = append(result, r)
	}
	return result, rows.Err()
}
func (s *Service) collectRecords(ctx context.Context, world int32) error {
	client := s.Privacy.producer
	q := fmt.Sprintf("mypage-world-%d/", world)
	for range 16 {
		job, e := client.call(ctx, q+"claim", "", map[string]int{"lease_seconds": 60})
		if e != nil || job.ID == "" {
			return e
		}
		if job.Lease == "" {
			return errors.New("missing lease")
		}
		if e = s.acceptRecord(ctx, world, job.Payload); e != nil {
			return e
		}
		if _, e = client.call(ctx, q+"jobs/"+job.ID+"/ack", "", map[string]string{"lease": job.Lease}); e != nil {
			return e
		}
	}
	return nil
}

// The queue's publisher ACL establishes world identity. Never use an untrusted
// payload to select the world. Old deliveries cannot recreate erased records.
func (s *Service) acceptRecord(ctx context.Context, world int32, p map[string]string) error {
	bad := errors.New("invalid world statistics")
	// The post-action projection covers all earlier revisions, including late or
	// duplicate battle deliveries. Never increment a second time for the same win.
	at, err := strconv.ParseInt(p["occurred_at"], 10, 64)
	switch p["type"] {
	case "player.progress.v1":
		if len(p) != 6 {
			return bad
		}
	case "fight_club.attack.v1":
		if len(p) != 10 || p["battle_id"] == "" || p["season"] == "" || (p["result"] != "win" && p["result"] != "loss") || (p["revenge"] != "true" && p["revenge"] != "false") {
			return bad
		}
	default:
		return bad
	}
	if err != nil || at <= 0 || p["server_id"] != fmt.Sprint(world) {
		return bad
	}
	id, e := strconv.ParseUint(p["pvid"], 10, 32)
	if e != nil || id == 0 {
		return bad
	}
	rev, e := strconv.ParseInt(p["revision"], 10, 64)
	if e != nil || rev <= 0 {
		return bad
	}
	raw, e := base64.RawURLEncoding.DecodeString(p["projection"])
	var b recordBody
	if e != nil || !json.Valid(raw) || decode(raw, &b) != nil || !b.valid() {
		return bad
	}
	reg, e := s.Servers(ctx)
	if e != nil {
		return e
	}
	v, ok := reg.Servers[world]
	if !ok || v.Erased || len(v.Languages) == 0 {
		return nil
	}
	name := v.Localizations[v.Languages[0]].Name
	body, _ := json.Marshal(b)
	return s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO world_records(pvid,server_id,revision,name,body)
 SELECT pvid,server_id,?,?,? FROM account_visits WHERE pvid=? AND server_id=?
 ON CONFLICT(pvid,server_id) DO UPDATE SET revision=excluded.revision,name=excluded.name,body=excluded.body
 WHERE excluded.revision>world_records.revision`, rev, name, body, id, world)
		return err
	})
}

// Matches Game Server clubSeason, with Monday 00:00 UTC rollover.
func leagueWeek(now time.Time) int64 { return (now.Unix()/86400 + 3) / 7 }

// Dormant players may have no new snapshot after a league ends.
func (b *recordBody) forLeague(week int64) {
	for _, c := range []map[string]int64{b.Lifetime.Counts, b.Run.Counts} {
		if _, ok := c["invites_week_used"]; ok && c["invites_week"] != week {
			c["invites_week_used"] = 0
		}
		delete(c, "invites_week")
	}
}

// Older worlds recorded the high water mark of sequentially cleared stages.
func (b *recordBody) upgrade() {
	for _, t := range []*recordTotals{&b.Lifetime, &b.Run} {
		c := t.Counts
		if c["stages"] > c["highest_stage"] {
			c["highest_stage"] = c["stages"]
		}
		for _, key := range []string{"stages", "areas", "victories"} {
			delete(c, key)
		}
	}
}
