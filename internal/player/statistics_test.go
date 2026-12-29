// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"
)

func TestStatisticsTallyTimelineAndExport(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 14, 23, 59, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	s.Accounts.Now = s.Now
	guest, err := s.Accounts.Register(accounts.WithServerSelection(ctx, 9), "_SR")
	if err != nil {
		t.Fatal(err)
	}
	id := guest.Account.PVID
	if err = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		_, e := tx.Exec("INSERT INTO social_totals(pvid,likes) VALUES(?,42)", id)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	check := func(days int64, worlds int) Statistics {
		t.Helper()
		stats, err := s.Statistics(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if stats.Days != days || stats.WorldsVisited != worlds {
			t.Fatalf("wrong stats: %+v", stats)
		}
		return stats
	}
	stats := check(1, 1)
	if stats.Likes != 42 {
		t.Fatal(stats.Likes)
	}
	if stats.PreviousLogin != nil || stats.DiscordLinkedAt != nil || !stats.WorldHistorySinceCreation {
		t.Fatal(stats)
	}
	now = now.Add(30 * time.Second)
	if _, err = s.Accounts.Authenticate(accounts.WithServerSelection(ctx, 9), "_SR", id, guest.VSToken); err != nil {
		t.Fatal(err)
	}
	stats = check(1, 1)
	if stats.PreviousLogin == nil || stats.SecondsSincePreviousLogin == nil || *stats.SecondsSincePreviousLogin != 30 {
		t.Fatal(stats)
	}
	now = now.Add(time.Minute) // UTC midnight is a new day, even under 24 hours.
	if _, err = s.Accounts.Authenticate(accounts.WithServerSelection(ctx, 3), "_SR", id, guest.VSToken); err != nil {
		t.Fatal(err)
	}
	check(2, 2)
	if _, err = s.Accounts.Authenticate(accounts.WithServerSelection(ctx, 55), "_SR", id, "wrong"); err == nil {
		t.Fatal("bad credential accepted")
	}
	check(2, 2)
	now = now.Add(4 * 24 * time.Hour)
	if _, err = s.Accounts.Authenticate(ctx, "_SR", id, guest.VSToken); err != nil {
		t.Fatal(err)
	}
	check(3, 2) // Absent dates are not counted.
	now = now.Add(-48 * time.Hour)
	if _, err = s.Accounts.Authenticate(ctx, "_SR", id, guest.VSToken); err != nil {
		t.Fatal(err)
	}
	stats = check(3, 2)
	if stats.WorldTimeline[0].ServerID != 9 || stats.WorldTimeline[1].ServerID != 3 {
		t.Fatal("timeline not chronological", stats)
	}
	// Link metadata is optional and does not reset the existing account tally.
	if err = s.change(ctx, func(st *State, _ *sql.Tx) error {
		st.Links["2001"] = Identity{PVID: id, DiscordID: "2001", LinkedAt: now}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	stats = check(3, 2)
	if stats.DiscordLinkedAt == nil || stats.DiscordLinkedDays == nil || *stats.DiscordLinkedDays != 0 {
		t.Fatal(stats)
	}
	servers, err := s.Servers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.change(ctx, func(st *State, tx *sql.Tx) error {
		r, err := s.DataRequest(ctx, tx, st, "2001", "export", 0, servers)
		if err != nil {
			return err
		}
		var doc struct {
			Statistics Statistics `json:"statistics"`
		}
		if err = json.Unmarshal(r.Export, &doc); err != nil {
			return err
		}
		if doc.Statistics.Days != 3 {
			t.Fatal("export missing tally", string(r.Export))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Deletion erases statistics alongside the account, not its reserved ID.
	login, err := s.Accounts.Authenticate(ctx, "_SR", id, guest.VSToken)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Unregister(ctx, id, login.OTP); err != nil {
		t.Fatal(err)
	}
	if err = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM account_activity WHERE pvid=?", id).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			t.Fatal("activity survived deletion")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestStatisticsLegacyAccountDoesNotInventHistory(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	v, err := s.Accounts.Register(ctx, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM account_activity WHERE pvid=?", v.Account.PVID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	stats, err := s.Statistics(ctx, v.Account.PVID)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Days != 0 || stats.TrackingSince != nil || stats.LastLogin != nil {
		t.Fatal(stats)
	}
	if _, err = s.Accounts.Authenticate(ctx, "_SR", v.Account.PVID, v.VSToken); err != nil {
		t.Fatal(err)
	}
	stats, err = s.Statistics(ctx, v.Account.PVID)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Days != 1 || stats.PreviousLogin != nil {
		t.Fatal(stats)
	}
}
