// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"time"
)

// Fetch one Game Chat snapshot outside the transaction. A missing entry
// falls back to the last visit. Heartbeats never write to PV.
type presenceSnapshot map[uint32]int64

func (p presenceSnapshot) lastSeen(id uint32, visit int64) int64 {
	if t := p[id]; t > 0 {
		return t
	}
	return visit
}

type ActivityWeights [6]int

func (s *Service) ConfigureVisitorWeights(raw string) error {
	if raw == "" {
		return nil
	}
	var w []int
	if json.Unmarshal([]byte(raw), &w) != nil || len(w) != 6 {
		return errors.New("expected six visitor weights")
	}
	for i, v := range w {
		if v < 1 || v > 10000 || i > 0 && v > w[i-1] {
			return errors.New("visitor weights must decrease or stay equal within 1..10000")
		}
	}
	s.VisitorWeights = ActivityWeights(w)
	return nil
}
func (w ActivityWeights) weight(age int64) int {
	if w == (ActivityWeights{}) {
		w = ActivityWeights{100, 50, 20, 10, 3, 1}
	}
	for i, limit := range [...]int64{900, 3600, 21600, 86400, 259200, 604800} {
		if age <= limit {
			return w[i]
		}
	}
	return 0
}

type visitor struct {
	id       uint32
	fallback bool
	order    float64
}

// A weighted random permutation without replacement. Keep paging stable for
// ten minutes per viewer and world. Older players fill only the remaining slots.
func rankVisitor(viewer, id uint32, world int32, now int64, weight int) visitor {
	digest := sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%d/%d", world, viewer, id, now/600)))
	u := float64(1+(binary.BigEndian.Uint64(digest[:8])>>12)) / (1<<52 + 1)
	return visitor{id, weight == 0, -math.Log(u) / float64(max(1, weight))}
}

const eligibleVisitor = ` FROM accounts a JOIN account_visits v ON v.pvid=a.pvid AND v.server_id=?
 JOIN nickname_claims n ON n.pvid=a.pvid
 WHERE a.account_kind='player' AND (a.frozen=0 OR a.resume_at<=?) AND a.pvid<>?
 AND EXISTS(SELECT 1 FROM account_games g WHERE g.pvid=a.pvid AND g.app_code=?)
 AND NOT EXISTS(SELECT 1 FROM social_ids WHERE low=min(a.pvid,?) AND high=max(a.pvid,?))
 AND ` + noBlock

type visitorCheck func(context.Context, int32, []uint32) ([]uint32, error)

func (s *Service) suggested(ctx context.Context, viewer uint32, otp string, f url.Values) (any, error) {
	start, count := number(f, "start"), number(f, "length")
	if count > 100 {
		return nil, errRelation
	}
	list := []socialRow{}
	result := func() socialRow { return socialRow{"list": list, "start": start, "length": len(list)} }
	app := s.requestApp(ctx)
	var world int32
	authorize := func(tx *sql.Tx) error {
		if _, e := s.Store.VerifyOTPTx(ctx, tx, app, viewer, otp, s.now()); e != nil {
			return e
		}
		return tx.QueryRow("SELECT world_id FROM game_sessions WHERE pvid=? AND app_code=?", viewer, app).Scan(&world)
	}
	if err := s.Store.Transaction(ctx, authorize); err != nil {
		return nil, err
	}
	if world <= 0 || count == 0 {
		return result(), nil
	}
	snapshot := s.gameChatSnapshot(ctx, world)
	now := s.now().Unix()
	args := []any{world, now, viewer, app, viewer, viewer, viewer, viewer}
	var pool []visitor
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		rows, e := tx.Query("SELECT a.pvid,v.last_at"+eligibleVisitor, args...)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var id uint32
			var visit int64
			if e := rows.Scan(&id, &visit); e != nil {
				return e
			}
			pool = append(pool, rankVisitor(viewer, id, world, now, s.VisitorWeights.weight(now-snapshot.lastSeen(id, visit))))
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(pool, func(i, j int) bool {
		if pool[i].fallback != pool[j].fallback {
			return !pool[i].fallback
		}
		return pool[i].order < pool[j].order
	})
	if uint64(start) >= uint64(len(pool)) {
		return result(), nil
	}
	// Ask for spare candidates in case a player has reset since their visit.
	// Never wait for the world while holding PV's SQLite connection.
	candidates := []uint32{}
	for _, p := range pool[start:min(uint64(len(pool)), uint64(start)+100)] {
		candidates = append(candidates, p.id)
	}
	check := s.CheckVisitors
	if check == nil && s.Mail != nil && s.Mail.HasSummary(world) {
		check = s.Mail.Visitors
	}
	if check == nil {
		return result(), nil
	}
	timeout, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	confirmed, e := check(timeout, world, candidates)
	if e != nil {
		return result(), nil
	}
	allowed := map[uint32]bool{}
	for _, id := range confirmed {
		allowed[id] = true
	}
	original := world
	err = s.change(ctx, func(st *State, tx *sql.Tx) error {
		if e := authorize(tx); e != nil {
			return e
		}
		if world != original {
			return errRelation
		}
		m := s.social(tx, st, viewer, app, world, snapshot)
		args[1] = m.now
		for _, id := range candidates {
			if !allowed[id] {
				continue
			}
			var one int
			e := tx.QueryRow("SELECT 1"+eligibleVisitor+" AND a.pvid=?", append(args, id)...).Scan(&one)
			if e == sql.ErrNoRows {
				continue
			}
			if e != nil {
				return e
			}
			row, e := m.profile(id)
			if e != nil {
				return e
			}
			list = append(list, row)
			if len(list) == int(count) {
				break
			}
		}
		return nil
	})
	return result(), err
}

// A detail lookup is never evidence of friendship. Only disclose VIP for
// requested, visible players with a visit to the authenticated world.
func visibleProfiles(tx *sql.Tx, viewer uint32, world int32, app string, now int64, requested []uint32, out socialRow) error {
	players := map[uint32]uint32{}
	npcs := []uint32{}
	raw, _ := json.Marshal(requested)
	rows, e := tx.Query(`SELECT a.pvid,a.account_kind,coalesce(v.vip_exp,0)
 FROM accounts a LEFT JOIN account_vip v ON v.pvid=a.pvid
 WHERE a.pvid IN (SELECT value FROM json_each(?)) AND a.pvid<>?
 AND EXISTS(SELECT 1 FROM account_games g WHERE g.pvid=a.pvid AND g.app_code=?)
 AND (a.account_kind='synthetic' OR (a.account_kind='player' AND (a.frozen=0 OR a.resume_at<=?)
 AND EXISTS(SELECT 1 FROM account_visits w WHERE w.pvid=a.pvid AND w.server_id=?)))
 AND `+noBlock, string(raw), viewer, app, now, world, viewer, viewer)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id, vip uint32
		var kind string
		if e := rows.Scan(&id, &kind, &vip); e != nil {
			return e
		}
		if kind == "synthetic" {
			npcs = append(npcs, id)
		} else {
			players[id] = vip
		}
	}
	out["profile_vip"], out["synthetic_profiles"] = players, npcs
	return rows.Err()
}
