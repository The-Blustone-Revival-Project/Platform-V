// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPrivacyWorkers(t *testing.T) {
	s := fixture(t)
	enableMessages(t, s)
	ctx := context.Background()
	s.Privacy = &PrivacyQueues{}
	v := link(t, s, "2001")
	worlds, e := s.Servers(ctx)
	if e != nil {
		t.Fatal(e)
	}
	request := func(kind string) Request {
		var r Request
		if err := s.change(ctx, func(st *State, tx *sql.Tx) error {
			var err error
			r, err = s.DataRequest(ctx, tx, st, "2001", kind, v.PVID, worlds)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if r.PVStatus != "pending" || len(r.SignedExport) != 0 {
			t.Fatal("not queued")
		}
		return r
	}
	read := func(id string) Request {
		var r Request
		if err := s.change(ctx, func(st *State, _ *sql.Tx) error { r = st.Requests[id]; return nil }); err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := request("export")
	root := os.Getenv("TEST_PRIVACY_QUEUE_DIR")
	if root != "" {
		s.Privacy, e = NewPrivacyQueues("https://127.0.0.1:19443", filepath.Join(root, "pv", "ca.crt"), func(k string) string {
			role, kind, _ := strings.Cut(strings.TrimPrefix(k, "ACCOUNT_QUEUE_"), "_")
			return filepath.Join(root, strings.ToLower(role), map[string]string{"CERT": "client.crt", "KEY": "client.key"}[kind])
		})
		if e != nil {
			t.Fatal(e)
		}
		tick := func() {
			if err := s.privacyTick(ctx); err != nil {
				t.Fatal(err)
			}
		}
		tick()
		signed := read(r.ID)
		if len(signed.SignedExport) == 0 || signed.PVStatus != "completed" || signed.Job == "" {
			t.Fatal("export incomplete")
		}
		if _, e = s.Privacy.producer.submit(ctx, "account-export", "duplicate-"+r.ID, map[string]string{"type": "account.export.v1", "request_id": r.ID}); e != nil {
			t.Fatal(e)
		}
		tick()
		if !bytes.Equal(signed.SignedExport, read(r.ID).SignedExport) {
			t.Fatal("signature changed")
		}
		if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
			_, e := tx.Exec("INSERT INTO account_visits(pvid,server_id,first_at,last_at) VALUES(?,?,?,?)", v.PVID, 4, s.now().Unix(), s.now().Unix())
			return e
		}); e != nil {
			t.Fatal(e)
		}
	}
	d := request("deletion")
	if read(d.ID).PVStatus != "pending" {
		t.Fatal("legacy worker stole deletion", e)
	}
	if len(read(r.ID).Export) != 0 || len(read(r.ID).SignedExport) != 0 {
		t.Fatal("export survived deletion")
	}
	if root != "" {
		// Simulate an old PV consumer interrupted during cutover. Its
		// lease must lapse before Queue can receive this original event.
		now := s.now()
		s.Now = func() time.Time { return now }
		var chatID string
		if err := s.serviceMessageChange(ctx, func(q *messageState) error {
			for id, m := range q.Events {
				if m.Kind == chatErasure {
					chatID = id
					m.Status = "leased"
					m.LeaseUntil = now.Add(time.Minute)
					q.Events[id] = m
				}
			}
			return nil
		}); err != nil || chatID == "" {
			t.Fatal("missing chat outbox", err)
		}
		if e = s.privacyTick(ctx); e != nil {
			t.Fatal(e)
		}
		if err := s.serviceMessageChange(ctx, func(q *messageState) error {
			if q.Events[chatID].Job != "" {
				t.Fatal("published before old lease expired")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Minute)
		if e = s.privacyTick(ctx); e != nil {
			t.Fatal(e)
		}
		if os.Getenv("TEST_PRIVACY_RECIPIENTS") == "1" {
			for role, name := range map[string]string{"chat": "account-delete-chat", "world-4": "account-delete-world-4"} {
				dir := filepath.Join(root, role)
				pub, err := NewNoticePublisher("https://127.0.0.1:19443", filepath.Join(dir, "ca.crt"), filepath.Join(dir, "client.crt"), filepath.Join(dir, "client.key"))
				if err != nil {
					t.Fatal(err)
				}
				client := privacyClient{pub.client, s.Privacy.producer.base}
				j, err := client.call(ctx, name+"/claim", "", map[string]int{"lease_seconds": 30})
				if err != nil || j.ID == "" {
					t.Fatal("missing child", err)
				}
				if role == "chat" {
					if j.Payload["event_id"] != chatID || j.Payload["discord_user_id"] != "2001" || j.Payload["pvid"] != "" {
						t.Fatal("chat disclosure")
					}
				} else if j.Payload["pvid"] != strconv.FormatUint(uint64(v.PVID), 10) || len(j.Payload) != 2 {
					t.Fatal("world disclosure")
				}
				if _, err = client.call(ctx, name+"/jobs/"+j.ID+"/ack", "", map[string]string{"lease": j.Lease}); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.privacyTick(ctx); err != nil {
				t.Fatal(err)
			}
			done := 0
			for _, v := range read(d.ID).Services {
				if v.Status == "completed" {
					done++
				}
			}
			if done != 2 {
				t.Fatal("missing downstream receipts", done)
			}
		}
		if read(d.ID).PVStatus != "completed" {
			t.Fatal("cleanup incomplete")
		}
	} else {
		for range 2 {
			if e = s.completeDeletion(ctx, d.ID); e != nil {
				t.Fatal(e)
			}
		}
		if read(d.ID).PVStatus != "completed" {
			t.Fatal("cleanup incomplete")
		}
	}
}

func runDeletionJobs(ctx context.Context, s *Service) error {
	var ids []string
	if e := s.change(ctx, func(st *State, _ *sql.Tx) error {
		for id, r := range st.Requests {
			if r.Kind == "deletion" {
				ids = append(ids, id)
			}
		}
		return nil
	}); e != nil {
		return e
	}
	for _, id := range ids {
		if e := s.completeDeletion(ctx, id); e != nil {
			return e
		}
	}
	return nil
}

// Run against a fresh, isolated workflow broker. The short interval is
// test-only. Production configuration uses a seven-day grace by default.
func TestDelayedErasureBroker(t *testing.T) {
	root := os.Getenv("TEST_PRIVACY_QUEUE_DIR")
	if root == "" {
		t.Skip("requires a disposable workflow broker")
	}
	s := fixture(t)
	s.Now = time.Now
	s.DeletionGrace = 2 * time.Second
	ctx := t.Context()
	var e error
	s.Privacy, e = NewPrivacyQueues("https://127.0.0.1:19443", filepath.Join(root, "pv", "ca.crt"), func(k string) string {
		role, kind, _ := strings.Cut(strings.TrimPrefix(k, "ACCOUNT_QUEUE_"), "_")
		return filepath.Join(root, strings.ToLower(role), map[string]string{"CERT": "client.crt", "KEY": "client.key"}[kind])
	})
	if e != nil {
		t.Fatal(e)
	}
	g, e := s.Accounts.Register(ctx, "_SR")
	if e != nil {
		t.Fatal(e)
	}
	r, e := s.unregister(ctx, g.Account.PVID, g.OTP)
	if e != nil {
		t.Fatal(e)
	}
	check := func(status string) {
		t.Helper()
		if e := s.privacyTick(ctx); e != nil {
			t.Fatal(e)
		}
		if e := s.change(ctx, func(st *State, _ *sql.Tx) error {
			v := st.Requests[r.ID]
			if v.PVStatus != status || v.Job == "" {
				t.Errorf("unexpected status %s", v.PVStatus)
			}
			return nil
		}); e != nil {
			t.Fatal(e)
		}
	}
	check("scheduled")
	time.Sleep(time.Until(*r.DeleteAt) + 100*time.Millisecond)
	check("completed")
}
