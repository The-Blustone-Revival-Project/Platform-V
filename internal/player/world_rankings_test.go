// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"
)

func TestWorldPercentiles(t *testing.T) {
	for _, n := range []int{9, 10, 99, 100, 101} {
		group := standings{scores: map[string][]score{}}
		for i := 1; i <= n; i++ {
			c := map[string]int64{"days": int64(n - i + 1), "areas": 1, "random": 100, "rare": 1}
			if i <= 2 {
				c["random"] = 100 * int64(i)
				c["rare"] = 10 * int64(i)
			}
			if i == n {
				c["random"] = 99
				c["rare"] = 99
			}
			group.add(uint32(i), recordBody{Resets: 1, Lifetime: recordTotals{Counts: c}}, false)
		}
		badges := group.badges()
		if n < 10 {
			if len(badges) != 0 {
				t.Fatal("small cohort")
			}
			continue
		}
		if badges[1]["days"] != (100+n-1)/n || badges[1]["resets"] != 0 || badges[1]["areas"] != 0 {
			t.Fatal(n, badges[1])
		}
		if badges[uint32(n)]["ratio"] != 0 {
			t.Fatal("insufficient pulls")
		}
		want := 0
		if n-1 >= minPlayers {
			want = (200 + n - 2) / (n - 1)
		}
		if badges[1]["ratio"] != want || badges[2]["ratio"] != want {
			t.Fatal("tie", n, badges[1], badges[2])
		}
	}
}

func TestDailyWorldRankingPublication(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return day }
	s.HonorWorld = 1
	exec := func(q string, args ...any) {
		t.Helper()
		if err := s.Store.Transaction(ctx, func(tx *sql.Tx) error { _, e := tx.ExecContext(ctx, q, args...); return e }); err != nil {
			t.Fatal(err)
		}
	}
	exec("WITH RECURSIVE ids(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM ids WHERE i<101) INSERT INTO reserved_pvids SELECT i FROM ids")
	exec(`INSERT INTO accounts(pvid,app_code,nickname,created_at,vs_hash,otp_cipher,account_kind)
 SELECT pvid,'test','',1,randomblob(32),X'',CASE WHEN pvid=101 THEN 'synthetic' ELSE 'player' END FROM reserved_pvids`)
	exec(`INSERT INTO world_records SELECT pvid,1,1,'Test',json_object('resets',pvid,'lifetime',json_object('counts',json_object('invites_held',pvid,'invites_week',?,'invites_week_used',pvid,'invites_best_week',pvid,'days',pvid,'pull_daily',pvid,'pull_GC2',1,'recruit_rank_1',pvid,'fuel_received',pvid,'fuel_used',101,'gem_daily',pvid,'support_requested',pvid))) FROM accounts`, leagueWeek(day))
	exec(`INSERT INTO world_records SELECT pvid,2,1,'Other',body FROM world_records WHERE server_id=1 AND pvid<=10`)
	rank := func(id int32) {
		t.Helper()
		if e := s.rankWorld(ctx, id); e != nil {
			t.Fatal(e)
		}
	}
	get := func(id uint32) []worldRecord {
		t.Helper()
		var records []worldRecord
		if e := s.Store.Transaction(ctx, func(tx *sql.Tx) error { var err error; records, err = s.records(ctx, tx, id); return err }); e != nil {
			t.Fatal(e)
		}
		return records
	}
	if get(100)[0].Top != nil {
		t.Fatal("read calculated rankings")
	}
	exec("UPDATE accounts SET nickname='Player'||pvid,nickname_confirmed=1")
	exec("INSERT INTO chat_stats VALUES(100,1,50,2,3,2)")
	rank(1)
	rank(2)
	leaders := func() map[string][]leaderName {
		r := get(1)[0]
		if r.Leaders != nil {
			t.Fatal("names outside My Page")
		}
		if err := s.Store.Transaction(ctx, func(tx *sql.Tx) error { return r.loadLeaders(ctx, tx, 1) }); err != nil {
			t.Fatal(err)
		}
		return r.Leaders
	}
	exec("INSERT INTO account_visits VALUES(1,2,1,1)")
	if len(leaders()) != 0 {
		t.Fatal("cross-world visibility")
	}
	exec("INSERT INTO account_visits VALUES(1,1,1,1)")
	held := leaders()["invites_held"]
	if len(held) != 5 {
		t.Fatal("invitation holders", held)
	}
	for i, row := range held {
		if row.Place != i+1 || row.Amount == nil || *row.Amount != int64(100-i) {
			t.Fatal("invitation balance", row)
		}
	}
	for _, metric := range []string{"invites_week_used", "invites_best_week"} {
		rows := leaders()[metric]
		if len(rows) != 5 || rows[0].Amount == nil || *rows[0].Amount != 100 || rows[1].Amount != nil {
			t.Fatal(metric, rows)
		}
	}
	day = day.AddDate(0, 0, 3)
	if len(leaders()["invites_week_used"]) != 0 || get(100)[0].Snapshot.Lifetime.Counts["invites_week_used"] != 0 || get(100)[0].Top["invites_week_used"] != 0 {
		t.Fatal("previous league visible")
	}
	day = day.AddDate(0, 0, -3)
	if rows := leaders()["days"]; len(rows) != 5 || rows[0].Name != "Player100" || rows[0].Place != 1 || get(100)[0].Top["chatSocial"] != 0 {
		t.Fatal(rows)
	}
	l := leaders()
	if len(l["recruits"]) != 5 || len(l["pull_daily"])+len(l["recruit_rank_1"]) != 0 {
		t.Fatal("recruit rankings", l)
	}
	if len(l["chatSocial"])+len(l["gem_daily"])+len(l["support_requested"]) != 0 {
		t.Fatal("unexpected rankings")
	}
	if w := l["fuel_wealth"]; len(w) != 5 || w[0].Amount == nil || *w[0].Amount != -1 || w[1].Amount != nil || l["days"][0].Amount != nil {
		t.Fatal("wealth snapshot", w)
	}
	exec("INSERT INTO social_edges VALUES(1,100,'block',1),(99,1,'block',1)")
	if rows := leaders()["days"]; len(rows) != 3 || rows[0].Place != 3 {
		t.Fatal(rows)
	}

	first := get(100)[0]
	if first.Top["days"] != 1 || first.Top["resets"] != 1 || first.RankedOn != "2026-12-25" || get(101)[0].Top != nil {
		t.Fatal("synthetic account or date", first)
	}
	if r := get(10)[1]; r.Top["days"] != 10 || r.Top["resets"] != 0 {
		t.Fatal("world separation", r)
	}
	exec("UPDATE world_records SET body='{}' WHERE pvid=100")
	rank(1)
	if get(100)[0].Top["days"] != 1 {
		t.Fatal("unexpected same-day change")
	}
	day = day.Add(24 * time.Hour)
	rank(1)
	if get(100)[0].Top["days"] != 0 || get(100)[0].Top["chatSocial"] != 0 || get(99)[0].Top["days"] != 1 {
		t.Fatal("new generation")
	}
	exec("DELETE FROM world_records WHERE pvid=99")
	exec("CREATE TEMP TABLE check_erased(n INTEGER CHECK(n=0))")
	exec("INSERT INTO check_erased SELECT COUNT(*) FROM world_leaders WHERE pvid=99")
	exec("INSERT INTO check_erased SELECT COUNT(*) FROM world_rankings WHERE pvid=99")
}

func BenchmarkWorldBadges(b *testing.B) {
	for range b.N {
		group := standings{scores: map[string][]score{}}
		for i := 1; i <= 10000; i++ {
			c := map[string]int64{}
			for k := 1; k <= 30; k++ {
				c[fmt.Sprintf("metric%d", k)] = int64(i * k % 7919)
			}
			group.add(uint32(i), recordBody{Lifetime: recordTotals{Counts: c}}, false)
		}
		group.badges()
	}
}

func TestNetWealthAndProgress(t *testing.T) {
	group := standings{scores: map[string][]score{}}
	for i := 1; i <= 10; i++ {
		c := map[string]int64{"fuel_received": int64(i), "fuel_used": 5, "stages": int64(i), "victories": 10, "areas": 1}
		b := recordBody{Lifetime: recordTotals{Counts: c, Hunters: map[string]string{"009": ""}}, Names: map[string]string{"009": "Akasha"}}
		if !b.valid() {
			t.Fatal("old snapshot")
		}
		group.add(uint32(i), b, false)
	}
	top := group.badges()
	if top[10]["highest_stage"] != 10 || top[10]["fuel_wealth"] != 10 || top[5]["fuel_wealth"] != 60 || top[2]["fuel_wealth"] != 90 {
		t.Fatal(top)
	}
}

func TestClubPlacement(t *testing.T) {
	group := standings{scores: map[string][]score{}}
	for i := 1; i <= 10; i++ {
		best := &clubRecord{Rank: i, Date: "2027-01-15"}
		best.Team.Refs = []string{"009"}
		best.Team.Power = i * 1000
		r := recordBody{Lifetime: recordTotals{Best: best, Hunters: map[string]string{"009": ""}}}
		if !r.valid() {
			t.Fatal("valid team rejected")
		}
		group.add(uint32(i), r, false)
		best.Team.Refs = []string{"010"}
		if r.valid() {
			t.Fatal("undiscovered team accepted")
		}
	}
	if top := group.badges(); top[1]["club_best"] != 10 || top[9]["club_best"] != 90 {
		t.Fatal(top)
	}
}
