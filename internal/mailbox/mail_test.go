// SPDX-License-Identifier: GPL-3.0-only
package mailbox

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/storage"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) (*Service, accounts.Login, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "accounts.db")
	db, err := storage.Open(path, make([]byte, 32))
	must(t, err)
	s := &Service{Store: db, App: "_SR", Worlds: map[int32]Destination{}, Authorize: func(context.Context, int32, string) error { return nil }}
	t.Cleanup(func() { s.Store.Close() })
	user, err := (accounts.Service{Repo: db}).Register(accounts.WithServerSelection(t.Context(), 4), s.App)
	must(t, err)
	return s, user, path
}

func call(t *testing.T, s *Service, u accounts.Login, op string, f url.Values) object {
	t.Helper()
	r, err := s.Native(t.Context(), u.Account.PVID, u.OTP, op, f)
	must(t, err)
	return r
}

func TestWorldIsolationAndPlatformReadState(t *testing.T) {
	s, u, _ := setup(t)
	id := u.Account.PVID
	for _, w := range []int32{0, 4, 5} {
		for range 2 {
			must(t, s.Publish(t.Context(), w, "", Publish{PVID: id, Event: "daily", Content: "private message"}))
		}
	}
	if err := s.Publish(t.Context(), 0, "", Publish{PVID: id, Event: "daily", Content: "changed"}); !errors.Is(err, Invalid) {
		t.Fatal(err)
	}
	if err := s.Publish(t.Context(), 0, "", Publish{PVID: id, Event: "expired", Content: "late", Expires: time.Now().Unix() - 1}); !errors.Is(err, Invalid) {
		t.Fatal(err)
	}
	list := call(t, s, u, "GetReceivedList", nil)
	if list["unread_count"] != 2 || len(list["list"].([]object)) != 2 {
		t.Fatal(list)
	}
	call(t, s, u, "Read", url.Values{"target_list": {"1"}})
	v, err := (accounts.Service{Repo: s.Store}).Authenticate(accounts.WithServerSelection(t.Context(), 5), s.App, id, u.VSToken)
	must(t, err)
	if _, err = s.Native(t.Context(), id, u.OTP, "GetReceivedList", nil); err == nil {
		t.Fatal("stale OTP")
	}
	list = call(t, s, v, "GetReceivedList", url.Values{"srv_id": {"4"}})
	if list["unread_count"] != 0 || len(list["list"].([]object)) != 1 {
		t.Fatal(list)
	}
	if _, err = s.Native(t.Context(), id, v.OTP, "Read", url.Values{"target_list": {"2"}}); !errors.Is(err, Invalid) {
		t.Fatal(err)
	}
	call(t, s, v, "Archive", url.Values{"target_list": {"1"}})
	if len(call(t, s, v, "GetReceivedList", nil)["list"].([]object)) != 0 {
		t.Fatal("archived mail visible")
	}
	must(t, s.Store.Transaction(t.Context(), func(tx *sql.Tx) error {
		var b []byte
		must(t, tx.QueryRow("SELECT body_cipher FROM player_mail LIMIT 1").Scan(&b))
		if bytes.Contains(b, []byte("private message")) {
			t.Fatal("plaintext")
		}
		rows, err := s.Export(t.Context(), tx, s.Store, id, s.App)
		if err != nil || len(rows) != 2 {
			t.Fatalf("export %v %v", rows, err)
		}
		_, err = tx.Exec("DELETE FROM accounts WHERE pvid=?", id)
		if err != nil {
			return err
		}
		var n int
		must(t, tx.QueryRow("SELECT count(*) FROM mail_delivery").Scan(&n))
		if n != 0 {
			t.Fatal("delivery survived deletion")
		}
		return nil
	}))
}

func TestPeerMail(t *testing.T) {
	s, a, _ := setup(t)
	b, err := (accounts.Service{Repo: s.Store}).Register(accounts.WithServerSelection(t.Context(), 4), s.App)
	must(t, err)
	x, y := a.Account.PVID, b.Account.PVID
	f := url.Values{"sender_pvid": {fmt.Sprint(x)}, "receiver_pvid": {fmt.Sprint(y)}, "content": {"hello"}}
	reject := func() {
		if _, err := s.Native(t.Context(), x, a.OTP, "Send", f); !errors.Is(err, Invalid) {
			t.Fatal("expected rejection", err)
		}
	}
	reject()
	exec := func(q string, args ...any) {
		must(t, s.Store.Transaction(t.Context(), func(tx *sql.Tx) error { _, err := tx.Exec(q, args...); return err }))
	}
	exec("INSERT INTO friendships VALUES(?,?,1)", min(x, y), max(x, y))
	f.Set("item_code", "gold")
	reject()
	f.Del("item_code")
	call(t, s, a, "Send", f)
	exec("INSERT INTO social_edges VALUES(?,?,'block',1)", y, x)
	reject()
	if _, err = s.Native(t.Context(), y, b.OTP, "RemoveReceived", url.Values{"target_list": {"1,99,"}}); !errors.Is(err, Invalid) {
		t.Fatal(err)
	}
	if call(t, s, b, "GetUnreadCount", nil)["unread_count"] != 1 {
		t.Fatal("partial delete")
	}
	call(t, s, b, "RemoveReceived", url.Values{"target_list": {"1,"}})
	if len(call(t, s, a, "GetSentList", nil)["list"].([]object)) != 1 {
		t.Fatal("lost sender copy")
	}
	call(t, s, a, "RemoveSent", url.Values{"target_list": {"1,"}})
	if len(call(t, s, a, "GetSentList", nil)["list"].([]object)) != 0 {
		t.Fatal("sender copy visible")
	}
}

type lostReply struct {
	keys  map[string]bool
	calls int
}

func (w *lostReply) OwnerID() string { return "owner" }

func (w *lostReply) Apply(_ context.Context, g Grant) error {
	w.calls++
	w.keys[g.ID] = true
	if w.calls == 1 {
		return context.DeadlineExceeded
	}
	return nil
}

// Seed a letter from before the switch to text-only publishing.
func (s *Service) seedLegacyMail(ctx context.Context, world int32, owner string, p Publish) error {
	if err := s.Publish(ctx, world, owner, p); !errors.Is(err, Invalid) {
		return errors.New("new attachments must be rejected")
	}
	return s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		_, err := s.insert(ctx, tx, letter{World: world, To: p.PVID, Created: time.Now().Unix(), Expires: p.Expires, Body: body{p.Content, p.Attachment, owner}}, p.Event)
		return err
	})
}
func TestLostReceiptAcrossRestart(t *testing.T) {
	s, u, path := setup(t)
	w := &lostReply{keys: map[string]bool{}}
	s.Worlds[4] = w
	p := Publish{PVID: u.Account.PVID, Event: "welcome", Content: "welcome", Attachment: &Attachment{"Fuel", []Item{{Code: "coupon", Quantity: 1}}}}
	if err := s.Publish(t.Context(), 0, "", p); !errors.Is(err, Invalid) {
		t.Fatal("platform reward")
	}
	must(t, s.seedLegacyMail(t.Context(), 4, "owner", p))
	f := url.Values{"message_id": {"1"}}
	if _, err := s.Native(t.Context(), p.PVID, u.OTP, "TakeAttachment", f); !errors.Is(err, Unavailable) {
		t.Fatal(err)
	}
	l := call(t, s, u, "GetReceivedList", nil)["list"].([]object)[0]
	if l["is_attachment_taken"] != 0 {
		t.Fatal("early success")
	}
	s.Store.Close()
	db, err := storage.Open(path, make([]byte, 32))
	must(t, err)
	s.Store = db
	for range 2 {
		r := call(t, s, u, "TakeAttachment", f)
		if r["unread_count"] != 0 || r["message_id"] != int64(1) {
			t.Fatal(r)
		}
	}
	if w.calls != 2 || len(w.keys) != 1 {
		t.Fatalf("calls %d grants %d", w.calls, len(w.keys))
	}
}

func TestReadRedeemsOnceAfterLostResponse(t *testing.T) {
	s, u, _ := setup(t)
	w := &lostReply{keys: map[string]bool{}}
	s.Worlds[4] = w
	p := Publish{PVID: u.Account.PVID, Event: "reward", Content: "gift", Attachment: &Attachment{"Free Manda", []Item{{Code: "FMD1", Quantity: 300}}}}
	must(t, s.seedLegacyMail(t.Context(), 4, "owner", p))
	f := url.Values{"target_list": {"1"}}
	if _, err := s.Native(t.Context(), p.PVID, "bad", "Read", f); err == nil || w.calls != 0 {
		t.Fatal("unauthorized delivery")
	}
	if _, err := s.Native(t.Context(), p.PVID, u.OTP, "Read", f); !errors.Is(err, Unavailable) {
		t.Fatal(err)
	}
	if call(t, s, u, "GetUnreadCount", nil)["unread_count"] != 1 {
		t.Fatal("lost receipt hid reward")
	}
	if n, err := s.RecoverOpened(t.Context(), 10); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	for range 2 {
		r := call(t, s, u, "Read", f)
		ids := r["target_list"].([]int64)
		if len(r) != 2 || len(ids) != 1 || ids[0] != 1 || r["unread_count"] != 0 {
			t.Fatal(r)
		}
	}
	call(t, s, u, "TakeAttachment", url.Values{"message_id": {"1"}})
	if w.calls != 2 || len(w.keys) != 1 {
		t.Fatal("grant repeated")
	}
}

func TestRecoveryOnlyCollectsPreviouslyOpenedRewards(t *testing.T) {
	s, u, _ := setup(t)
	w := &lostReply{keys: map[string]bool{}}
	s.Worlds[4] = w
	for _, event := range []string{"legacy", "unseen"} {
		must(t, s.seedLegacyMail(t.Context(), 4, "owner", Publish{PVID: u.Account.PVID, Event: event, Content: "gift", Attachment: &Attachment{"Fuel", []Item{{Code: "coupon", Quantity: 1}}}}))
	}
	must(t, s.Store.Transaction(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE mail_delivery SET opened=1 WHERE id=1")
		return err
	}))
	if n, err := s.RecoverOpened(t.Context(), 10); n != 0 || !errors.Is(err, Unavailable) {
		t.Fatal(n, err)
	}
	for _, expected := range []int{1, 0} {
		n, err := s.RecoverOpened(t.Context(), 10)
		if err != nil || n != expected {
			t.Fatal(n, err)
		}
	}
	if w.calls != 2 || len(w.keys) != 1 || call(t, s, u, "GetUnreadCount", nil)["unread_count"] != 1 {
		t.Fatal("recovery duplicated or took unseen mail")
	}
}
