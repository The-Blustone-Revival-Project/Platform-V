// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"context"
	"database/sql"
	"encoding/json"
	"math/bits"
	"sort"
	"strings"
	"time"
)

const (
	rankBatch  = 64
	minPlayers = 10
	minDraws   = 100
)

type score struct {
	player       uint32
	value, total uint64
}

// Compare fractions exactly, including equivalent rates like 1/100 and
// 3/300. Cross products can overflow a single 64-bit word.
func (a score) higher(b score) bool {
	if a.total == b.total {
		return a.value > b.value
	}
	ah, al := bits.Mul64(a.value, b.total)
	bh, bl := bits.Mul64(b.value, a.total)
	return ah > bh || ah == bh && al > bl
}

const wealthOffset int64 = 9_000_000_000_000_001

// Also suppress old cached leaderboards before the next daily calculation.
func unranked(k string) bool {
	return k == "invites_week" || strings.HasPrefix(k, "pull_") || strings.HasPrefix(k, "recruit_rank_") || strings.HasPrefix(k, "chat") || strings.HasPrefix(k, "support_") || strings.HasPrefix(k, "gem_")
}

func showLeaderAmount(metric string, place int) bool {
	if metric == "invites_held" {
		return true
	}
	if place != 1 {
		return false
	}
	switch metric {
	case "fuel_wealth", "rupees_wealth", "helium_wealth", "invites_wealth", "manda_wealth",
		"invites_week_used", "invites_best_week":
		return true
	}
	return false
}

type leader struct {
	amount *int64
	metric string
	place  int
	player uint32
}
type leaderName struct {
	Amount *int64 `json:"amount,omitempty"`
	Place  int    `json:"place"`
	Name   string `json:"name"`
}
type standings struct {
	leaders             []leader
	players, recruiters int
	scores              map[string][]score
}

func (t *standings) add(id uint32, record recordBody, honor bool) {
	record.upgrade()
	t.players++
	add := func(key string, value, total int64) {
		if value > 0 {
			t.scores[key] = append(t.scores[key], score{id, uint64(value), uint64(total)})
		}
	}
	if honor {
		add("resets", record.Resets, 1)
	}
	if best := record.Lifetime.Best; best != nil {
		// Lower placement wins. Never break a shared rank by power or date.
		add("club_best", 1, int64(best.Rank))
	}
	add("hunters", int64(len(record.Lifetime.Hunters)), 1)
	c := record.Lifetime.Counts
	var recruits int64
	for k, n := range c {
		if strings.HasPrefix(k, "pull_") {
			recruits += n
		}
		if unranked(k) {
			continue
		}
		switch k {
		case "random", "rare", "streak":
			continue
		}
		add(k, n, 1)
	}
	add("recruits", recruits, 1)
	// Shift signed net flows into the positive score range without changing order.
	for _, key := range []string{"fuel", "rupees", "helium", "invites", "manda"} {
		received, spent := c[key+"_received"], c[key+"_used"]
		if received != 0 || spent != 0 {
			add(key+"_wealth", wealthOffset+received-spent, 1)
		}
	}
	if c["random"] >= minDraws {
		t.recruiters++
		add("ratio", c["rare"], c["random"])
	}
}

func (t *standings) badges() map[uint32]map[string]int {
	out := make(map[uint32]map[string]int)
	for key, list := range t.scores {
		n := t.players
		// Only players with observed transactions participate in net wealth.
		if strings.HasSuffix(key, "_wealth") {
			n = len(list)
		}
		if key == "ratio" {
			n = t.recruiters
		}
		if n < minPlayers {
			continue
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].higher(list[j]) {
				return true
			}
			return !list[j].higher(list[i]) && list[i].player < list[j].player
		})
		for start := 0; start < len(list); {
			end := start + 1
			for end < len(list) && !list[start].higher(list[end]) {
				end++
			}
			// Include the whole tied group and round up. Ten players tied for
			// first in a field of 100 all receive Top 10%, never Top 1%.
			for i := start; i < min(5, end); i++ {
				v := leader{metric: key, place: start + 1, player: list[i].player}
				if showLeaderAmount(key, v.place) {
					amount := int64(list[i].value)
					if strings.HasSuffix(key, "_wealth") {
						amount -= wealthOffset
					}
					v.amount = &amount
				}
				t.leaders = append(t.leaders, v)
			}
			top := (100*end + n - 1) / n
			if top < 100 {
				for _, v := range list[start:end] {
					if out[v.player] == nil {
						out[v.player] = map[string]int{}
					}
					out[v.player][key] = top
				}
			}
			start = end
		}
	}
	return out
}

// PV shares one SQLite connection with gameplay. Release it between
// batches and do all JSON decoding and sorting outside transactions.
func (s *Service) rankWorld(ctx context.Context, world int32) error {
	now := s.now().UTC()
	day := now.Format(time.DateOnly)
	var done bool
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM ranking_days WHERE server_id=? AND day>=?)", world, day).Scan(&done)
	})
	if err != nil || done {
		return err
	}
	// Keep the published generation visible while clearing expired or
	// partially staged results. Bound cleanup writes like normal writes.
	for {
		var removed int64
		err = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
			result, e := tx.ExecContext(ctx, `DELETE FROM world_rankings WHERE rowid IN (
 SELECT rowid FROM world_rankings WHERE server_id=? AND day<>coalesce(
 (SELECT day FROM ranking_days WHERE server_id=?),'') LIMIT ?)`, world, world, rankBatch)
			if e != nil {
				return e
			}
			removed, e = result.RowsAffected()
			return e
		})
		if err != nil {
			return err
		}
		if removed < rankBatch {
			break
		}
	}

	t := standings{scores: make(map[string][]score)}
	var cursor uint32
	type input struct {
		id   uint32
		body []byte
	}
	for {
		var page []input
		err = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
			rows, e := tx.QueryContext(ctx, `SELECT w.pvid,w.body
 FROM world_records w JOIN accounts a ON a.pvid=w.pvid
 WHERE w.server_id=? AND w.pvid>? AND a.account_kind='player' ORDER BY w.pvid LIMIT ?`, world, cursor, rankBatch)
			if e != nil {
				return e
			}
			defer rows.Close()
			for rows.Next() {
				var r input
				if e = rows.Scan(&r.id, &r.body); e != nil {
					return e
				}
				page = append(page, r)
			}
			return rows.Err()
		})
		if err != nil {
			return err
		}
		for _, r := range page {
			var b recordBody
			if err = json.Unmarshal(r.body, &b); err != nil {
				return err
			}
			b.forLeague(leagueWeek(now))
			t.add(r.id, b, world == s.HonorWorld)
			cursor = r.id
		}
		if len(page) < rankBatch {
			break
		}
	}
	if t.players == 0 {
		return nil
	}
	// Stage one generation. A single marker switches readers only after
	// every page succeeds. A concurrent erasure must never recreate a row.
	var batch []input
	flush := func() error {
		return s.Store.Transaction(ctx, func(tx *sql.Tx) error {
			stmt, e := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO world_rankings(pvid,server_id,day,badges)
 SELECT w.pvid,w.server_id,?,? FROM world_records w JOIN accounts a ON a.pvid=w.pvid
 WHERE w.pvid=? AND w.server_id=? AND a.account_kind='player'`)
			if e != nil {
				return e
			}
			defer stmt.Close()
			for _, r := range batch {
				if _, e = stmt.ExecContext(ctx, day, r.body, r.id, world); e != nil {
					return e
				}
			}
			return nil
		})
	}
	for id, badges := range t.badges() {
		data, e := json.Marshal(badges)
		if e != nil {
			return e
		}
		batch = append(batch, input{id: id, body: data})
		if len(batch) == rankBatch {
			if err = flush(); err != nil {
				return err
			}
			batch = batch[:0]
		}
	}
	if len(batch) > 0 {
		if err = flush(); err != nil {
			return err
		}
	}
	return s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		if _, e := tx.ExecContext(ctx, "DELETE FROM world_leaders WHERE server_id=?", world); e != nil {
			return e
		}
		stmt, e := tx.PrepareContext(ctx, `INSERT INTO world_leaders(server_id,day,metric,place,pvid,net_amount) SELECT server_id,?,?,?,pvid,? FROM world_records WHERE server_id=? AND pvid=?`)
		if e != nil {
			return e
		}
		defer stmt.Close()
		for _, v := range t.leaders {
			if _, e = stmt.ExecContext(ctx, day, v.metric, v.place, v.amount, world, v.player); e != nil {
				return e
			}
		}
		_, e = tx.ExecContext(ctx, "INSERT OR REPLACE INTO ranking_days VALUES(?,?)", world, day)
		return e
	})
}

// Resolve names only for the signed-in browser. A block or name change takes
// effect immediately, without waiting for the next standings calculation.
func (r *worldRecord) loadLeaders(ctx context.Context, tx *sql.Tx, viewer uint32) error {
	if r.RankedOn == "" {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT l.metric,l.place,a.nickname,l.net_amount FROM world_leaders l JOIN accounts a ON a.pvid=l.pvid
 WHERE l.server_id=? AND l.day=? AND a.account_kind='player' AND a.frozen=0 AND a.nickname_confirmed=1 AND a.nickname<>'' AND `+noBlock+`
 AND EXISTS(SELECT 1 FROM account_visits WHERE pvid=? AND server_id=l.server_id)
 AND EXISTS(SELECT 1 FROM world_records w JOIN accounts p ON p.pvid=w.pvid WHERE w.server_id=? AND p.account_kind='player' LIMIT 1 OFFSET ?)
 ORDER BY l.metric,l.place,l.pvid`, r.World, r.RankedOn, viewer, viewer, viewer, r.World, minPlayers-1)
	if err != nil {
		return err
	}
	defer rows.Close()
	r.Leaders = map[string][]leaderName{}
	for rows.Next() {
		var key string
		var v leaderName
		if err = rows.Scan(&key, &v.Place, &v.Name, &v.Amount); err != nil {
			return err
		}
		if unranked(key) || (key == "invites_week_used" && r.staleLeague) {
			continue
		}
		if !showLeaderAmount(key, v.Place) {
			v.Amount = nil
		}
		r.Leaders[key] = append(r.Leaders[key], v)
	}
	return rows.Err()
}
