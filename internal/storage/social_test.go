// SPDX-License-Identifier: GPL-3.0-only
package storage

import (
	"blustone-platformv/internal/accounts"
	"context"
	"path/filepath"
	"slices"
	"testing"
)

func TestAccountDeletionCascadesAcrossSocialData(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "pv.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	svc := accounts.Service{Repo: s}
	var ids []int64
	for range 3 {
		a, err := svc.Register(context.Background(), "_SR")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, int64(a.Account.PVID))
	}
	slices.Sort(ids)
	a, b, c := ids[0], ids[1], ids[2]
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, pair := range [][2]int64{{a, b}, {b, c}, {a, c}} {
		x, y := pair[0], pair[1]
		exec("INSERT INTO friendships VALUES(?,?,1)", x, y)
		for _, kind := range []string{"request", "block", "like", "recommendation", "invitation"} {
			exec("INSERT INTO social_edges VALUES(?,?,?,1)", x, y, kind)
		}
		exec("INSERT INTO player_mail(sender_pvid,recipient_pvid,sent_at,body_cipher) VALUES(?,?,1,X'01')", x, y)
	}
	for _, id := range ids {
		exec("INSERT INTO account_vip VALUES(?,100)", id)
		exec("INSERT INTO veteran_daily VALUES(?, '2026-12-31')", id)
		exec("INSERT INTO player_mail(recipient_pvid,sent_at,body_cipher) VALUES(?,1,X'02')", id)
	}
	exec("DELETE FROM accounts WHERE pvid=?", b)
	for table, want := range map[string]int{"friendships": 1, "social_edges": 5, "player_mail": 3, "account_vip": 2, "veteran_daily": 2, "reserved_pvids": 3} {
		var got int
		if err := s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&got); err != nil || got != want {
			t.Errorf("%s got %d want %d: %v", table, got, want, err)
		}
	}
}
