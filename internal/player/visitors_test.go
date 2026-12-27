// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"testing"
)

func TestVisitorWeights(t *testing.T) {
	var s Service
	for age, w := range map[int64]int{0: 100, 900: 100, 901: 50, 3601: 20, 21601: 10, 86401: 3, 259201: 1, 604801: 0} {
		if s.VisitorWeights.weight(age) != w {
			t.Fatal(age)
		}
	}
	var wins int
	for i := uint32(1); i <= 1000; i++ {
		if rankVisitor(i, 13, 1, 0, 100).order < rankVisitor(i, 14, 1, 0, 1).order {
			wins++
		}
	}
	if wins < 950 {
		t.Fatal(wins)
	}
	if s.ConfigureVisitorWeights("[9,8,7,6,5,1]") != nil || s.VisitorWeights.weight(100) != 9 {
		t.Fatal("custom weights")
	}
	for _, raw := range []string{"[]", "[0,0,0,0,0,0]", "[1,2,3,4,5,6]"} {
		if s.ConfigureVisitorWeights(raw) == nil {
			t.Fatal(raw)
		}
	}
	if (presenceSnapshot{7: 50}).lastSeen(7, 20) != 50 {
		t.Fatal("chat precedence")
	}
}

func TestVisitorsAndProfileScope(t *testing.T) {
	s := fixture(t)
	ctx := accounts.WithServerSelection(t.Context(), 4)
	viewer, err := s.Accounts.Register(ctx, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	me := viewer.Account.PVID
	var ids []uint32
	for _, world := range []int32{4, 4, 4, 4, 4, 5, 4} {
		user, e := s.Accounts.Register(accounts.WithServerSelection(ctx, world), "_SR")
		if e != nil {
			t.Fatal(e)
		}
		ids = append(ids, user.Account.PVID)
	}
	recent, old, reset, blocked, reverse, other, frozen := ids[0], ids[1], ids[2], ids[3], ids[4], ids[5], ids[6]
	now := s.now().Unix()
	if err = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			if _, e := tx.Exec("UPDATE nickname_claims SET name_key=? WHERE pvid=?", fmt.Sprint(id), id); e != nil {
				return e
			}
		}
		if _, e := tx.Exec("UPDATE account_visits SET last_at=? WHERE pvid=?", now-8*86400, old); e != nil {
			return e
		}
		if _, e := tx.Exec("UPDATE accounts SET frozen=1 WHERE pvid=?", frozen); e != nil {
			return e
		}
		_, e := tx.Exec("INSERT INTO social_edges VALUES(?,?,'block',?),(?,?,'block',?)", me, blocked, now, reverse, me, now)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	f := url.Values{"length": {"10"}}
	get := func() []socialRow {
		v, e := s.relate(ctx, me, viewer.OTP, "GetSuggestedFriendList", f)
		if e != nil {
			t.Fatal(e)
		}
		return v.(socialRow)["list"].([]socialRow)
	}
	if len(get()) != 0 {
		t.Fatal("no world confirmation")
	}
	s.CheckVisitors = func(_ context.Context, world int32, candidates []uint32) ([]uint32, error) {
		if world != 4 || len(candidates) != 3 || candidates[2] != old {
			t.Fatal(world, candidates)
		}
		return []uint32{old, recent, other, reverse}, nil
	}
	rows := get()
	if len(rows) != 2 || rows[0]["pvid"] != recent || rows[1]["pvid"] != old || rows[1]["utc"] != now-8*86400 {
		t.Fatal(rows)
	}
	c, err := s.ResolvePlayerContext(ctx, me, viewer.OTP, 4, "", true, ids...)
	if err != nil {
		t.Fatal(err)
	}
	profiles := c.WorldContext["profile_vip"].(map[uint32]uint32)
	if len(profiles) != 3 || c.WorldContext["friend_vip"] != nil {
		t.Fatal(c)
	}
	for _, id := range []uint32{recent, old, reset} {
		if _, ok := profiles[id]; !ok {
			t.Fatal(id)
		}
	}
	// A block committed during the external call must win the race.
	s.CheckVisitors = func(_ context.Context, _ int32, _ []uint32) ([]uint32, error) {
		_, e := s.relate(ctx, me, viewer.OTP, "Block", url.Values{"target_list": {fmt.Sprintf("[%d]", recent)}})
		if e != nil {
			t.Fatal(e)
		}
		return []uint32{recent}, nil
	}
	if len(get()) != 0 {
		t.Fatal("late block ignored")
	}
}
