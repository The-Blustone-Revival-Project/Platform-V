// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"context"
	"database/sql"
	"encoding/json"
	"math/bits"
	"sort"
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

type standings struct {
	players, recruiters int
	scores              map[string][]score
}

func (t *standings) add(id uint32, record recordBody, honor bool) {
	t.players++
	add := func(key string, value, total int64) {
		if value > 0 {
			t.scores[key] = append(t.scores[key], score{id, uint64(value), uint64(total)})
		}
	}
	if honor {
		add("resets", record.Resets, 1)
	}
	add("hunters", int64(len(record.Lifetime.Hunters)), 1)
	c := record.Lifetime.Counts
	for k, n := range c {
		switch k {
		case "random", "rare", "streak":
			continue
		}
		add(k, n, 1)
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
		if key == "ratio" {
			n = t.recruiters
		}
		if n < minPlayers {
			continue
		}
		sort.Slice(list, func(i, j int) bool { return list[i].higher(list[j]) })
		for start := 0; start < len(list); {
			end := start + 1
			for end < len(list) && !list[start].higher(list[end]) {
				end++
			}
			// Include the whole tied group and round up. Ten players tied for
			// first in a field of 100 all receive Top 10%, never Top 1%.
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
	day := s.now().Format(time.DateOnly)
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
			rows, e := tx.QueryContext(ctx, `SELECT w.pvid,w.body FROM world_records w JOIN accounts a ON a.pvid=w.pvid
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
		batch = append(batch, input{id, data})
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
		_, e := tx.ExecContext(ctx, "INSERT OR REPLACE INTO ranking_days VALUES(?,?)", world, day)
		return e
	})
}
