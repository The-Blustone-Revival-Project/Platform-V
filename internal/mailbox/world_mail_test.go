// SPDX-License-Identifier: GPL-3.0-only
package mailbox

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/registry"
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestOwnerDelivery(t *testing.T) {
	s, u, _ := setup(t)
	ctx := t.Context()
	now := time.Now().Unix()
	reg := func(w int32) accounts.Login {
		v, e := (accounts.Service{Repo: s.Store}).Register(accounts.WithServerSelection(ctx, w), s.App)
		must(t, e)
		return v
	}
	other := reg(5)
	job := WorldMail{ID: "all", Sender: other.Account.PVID, Proof: "proof", Start: now + 30, World: 4, Owner: "2001", Content: "Hello!"}
	must(t, s.QueueWorldMail(ctx, job))
	must(t, s.QueueWorldMail(ctx, job))
	must(t, s.DeliverBatch(ctx, now, allowOwner))
	if call(t, s, u, "GetUnreadCount", nil)["unread_count"] != 0 {
		t.Fatal("early delivery")
	}
	must(t, s.DeliverBatch(ctx, now+30, allowOwner))
	must(t, s.QueueWorldMail(ctx, job))
	must(t, s.DeliverBatch(ctx, now+31, allowOwner))
	list := call(t, s, u, "GetReceivedList", nil)["list"].([]object)
	if len(list) != 1 || list[0]["sender_pvid"] != other.Account.PVID || list[0]["content"] != "Hello!" || list[0]["sender_pvid"] == uint32(0) || list[0]["attachment"] != nil {
		t.Fatal(list)
	}
	if call(t, s, other, "GetUnreadCount", nil)["unread_count"] != 0 {
		t.Fatal("wrong world")
	}
	job.ID = "login"
	job.Start = now
	job.End = now + 60
	must(t, s.QueueWorldMail(ctx, job))
	newcomer := reg(4)
	must(t, s.DeliverBatch(ctx, now+61, allowOwner))
	if call(t, s, newcomer, "GetUnreadCount", nil)["unread_count"] != 1 || call(t, s, u, "GetUnreadCount", nil)["unread_count"] != 1 {
		t.Fatal("login eligibility")
	}
	must(t, s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		_, e := tx.Exec("INSERT INTO social_edges VALUES(?,?,'block',1)", u.Account.PVID, other.Account.PVID)
		return e
	}))
	job.ID = "blocked"
	job.End = 0
	job.Recipient = u.Account.PVID
	must(t, s.QueueWorldMail(ctx, job))
	must(t, s.DeliverBatch(ctx, now+63, allowOwner))
	if call(t, s, u, "GetUnreadCount", nil)["unread_count"] != 1 {
		t.Fatal("blocked sender")
	}
	must(t, s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		_, e := tx.Exec("DELETE FROM social_edges WHERE kind='block'")
		return e
	}))
	job.ID = "revoked"
	job.End = 0
	must(t, s.QueueWorldMail(ctx, job))
	must(t, s.DeliverBatch(ctx, now+70, func(context.Context, int32, string, uint32) error { return &registry.Fault{Status: 403} }))
	must(t, s.DeliverBatch(ctx, now+80, allowOwner))
	if call(t, s, u, "GetUnreadCount", nil)["unread_count"] != 1 {
		t.Fatal("revoked owner")
	}
}

func TestMailBatchResume(t *testing.T) {
	s, _, _ := setup(t)
	ctx := t.Context()
	now := time.Now().Unix() + 1
	must(t, s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		for id := 1; id <= 68; id++ {
			if _, e := tx.Exec("INSERT INTO reserved_pvids VALUES(?)", id); e != nil {
				return e
			}
			if _, e := tx.Exec("INSERT INTO accounts(pvid,app_code,nickname,created_at,vs_hash,otp_cipher) VALUES(?,'_SR','guest',1,randomblob(32),X'')", id); e != nil {
				return e
			}
			if _, e := tx.Exec("INSERT INTO account_visits VALUES(?,4,1,1)", id); e != nil {
				return e
			}
		}
		return nil
	}))
	must(t, s.QueueWorldMail(ctx, WorldMail{ID: "bulk", Sender: 1, Proof: "bulk", Start: now, World: 4, Owner: "owner", Content: "hello"}))
	for i, want := range []int{64, 69, 69} {
		must(t, s.DeliverBatch(ctx, now+int64(i), allowOwner))
		must(t, s.Store.Transaction(ctx, func(tx *sql.Tx) error {
			var n, distinct int
			err := tx.QueryRow("SELECT count(*),count(distinct recipient_pvid) FROM player_mail").Scan(&n, &distinct)
			if n != want || n != distinct {
				t.Fatal(i, n, distinct, err)
			}
			return err
		}))
	}
}

func allowOwner(context.Context, int32, string, uint32) error { return nil }
