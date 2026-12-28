// SPDX-License-Identifier: GPL-3.0-only
package mailbox

import (
	"blustone-platformv/internal/accounts"
	"database/sql"
	"errors"
	"net/url"
	"testing"
	"time"
)

func TestSharedMailRetention(t *testing.T) {
	s, recipient, _ := setup(t)
	ctx := t.Context()
	sender, err := (accounts.Service{Repo: s.Store}).Register(accounts.WithServerSelection(ctx, 4), s.App)
	must(t, err)
	now := time.Now().Truncate(time.Second)
	cutoff := now.Add(-7 * 24 * time.Hour).Unix()
	must(t, s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		for _, l := range []letter{
			{Created: cutoff},
			{Created: cutoff - 1},
			{Created: now.Unix() - 60, Expires: now.Unix()},
			{Created: now.Unix() - 60, Expires: now.Unix() + 30*86400},
		} {
			l.World = 4
			l.From = sender.Account.PVID
			l.To = recipient.Account.PVID
			l.Body.Text = "hello"
			if _, e := s.insert(ctx, tx, l, nil); e != nil {
				return e
			}
		}
		_, err := tx.Exec("UPDATE mail_delivery SET archived=1,opened=1 WHERE id=2")
		return err
	}))
	for _, v := range []struct {
		u  accounts.Login
		op string
	}{{sender, "GetSentList"}, {recipient, "GetReceivedList"}} {
		if rows := call(t, s, v.u, v.op, nil)["list"].([]object); len(rows) != 1 || rows[0]["id"] != int64(4) {
			t.Fatal(v.op, rows)
		}
	}
	if call(t, s, recipient, "GetUnreadCount", nil)["unread_count"] != 1 {
		t.Fatal("expired unread")
	}
	must(t, s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		rows, e := s.Export(ctx, tx, s.Store, sender.Account.PVID, s.App)
		if e != nil || len(rows) != 1 || rows[0]["expires_at"] != now.Unix()-60+7*86400 {
			t.Fatal(rows, e)
		}
		return nil
	}))
	check := func(want int) {
		must(t, s.Store.Transaction(ctx, func(tx *sql.Tx) error {
			var letters, metadata int
			err := tx.QueryRow("SELECT (SELECT count(*) FROM player_mail),(SELECT count(*) FROM mail_delivery)").Scan(&letters, &metadata)
			if letters != want || metadata != want {
				t.Fatal(letters, metadata)
			}
			return err
		}))
	}
	must(t, s.Prune(ctx, now))
	check(1)
	s.RetentionDays = 1
	must(t, s.Prune(ctx, now.Add(24*time.Hour)))
	check(0)
}

func TestLoginLetterDoesNotReturnAfterPruning(t *testing.T) {
	s, sender, _ := setup(t)
	ctx := accounts.WithServerSelection(t.Context(), 4)
	now := time.Now().Unix()
	job := WorldMail{ID: "event", Proof: "proof", Sender: sender.Account.PVID, World: 4, Owner: "owner", Content: "hello", Start: now, End: now + 20*86400}
	must(t, s.QueueWorldMail(ctx, job))
	service := accounts.Service{Repo: s.Store}
	u, e := service.Register(ctx, s.App)
	must(t, e)
	must(t, s.DeliverBatch(ctx, now+1, allowOwner))
	if call(t, s, u, "GetUnreadCount", nil)["unread_count"] != 1 {
		t.Fatal("missing letter")
	}
	must(t, s.Prune(ctx, time.Unix(now+8*86400, 0)))
	again, e := service.Authenticate(ctx, s.App, u.Account.PVID, u.VSToken)
	must(t, e)
	must(t, s.DeliverBatch(ctx, now+8*86400, allowOwner))
	if call(t, s, again, "GetUnreadCount", nil)["unread_count"] != 0 {
		t.Fatal("delivery repeated")
	}
}

func TestExpiredPendingGrant(t *testing.T) {
	s, u, _ := setup(t)
	ctx := t.Context()
	dst := &lostReply{keys: map[string]bool{}}
	s.Worlds[4] = dst
	must(t, s.seedLegacyMail(ctx, 4, "owner", Publish{PVID: u.Account.PVID, Event: "legacy", Content: "gift", Attachment: &Attachment{"Fuel", []Item{{Code: "coupon", Quantity: 1}}}}))
	if _, e := s.Native(ctx, u.Account.PVID, u.OTP, "Read", url.Values{"target_list": {"1"}}); !errors.Is(e, Unavailable) {
		t.Fatal(e)
	}
	must(t, s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		_, e := tx.Exec("UPDATE player_mail SET sent_at=1")
		return e
	}))
	if call(t, s, u, "GetUnreadCount", nil)["unread_count"] != 0 {
		t.Fatal("expired pending letter stayed visible")
	}
	must(t, s.Prune(ctx, time.Now()))
	must(t, s.Prune(ctx, time.Now()))
	if dst.calls != 2 || len(dst.keys) != 1 {
		t.Fatal("grant did not use the original key")
	}
	must(t, s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		var n int
		e := tx.QueryRow("SELECT count(*) FROM player_mail").Scan(&n)
		if n != 0 {
			t.Fatal("settled letter retained")
		}
		return e
	}))
}
