// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"
	"blustone-platformv/internal/storage"

	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"

	"testing"
	"time"
)

const subscriptionJSON = `{"identities":{"spiffe://test/chat":"chat","spiffe://test/game":"game","spiffe://test/other":"other"},"services":{"chat":{"kind":"chat","app_code":"_SR","server_ids":[]},"game":{"kind":"game","app_code":"_SR","server_ids":[4]},"other":{"kind":"game","app_code":"_SR","server_ids":[8]}}}`

func enableMessages(t *testing.T, s *Service) {
	t.Helper()
	c, e := ParseMessageSubscriptions([]byte(subscriptionJSON), "_SR")
	if e != nil {
		t.Fatal(e)
	}
	s.Messages = c
	if err := s.Registry.Repo.System(context.Background(), func(st *registry.State) error {
		for _, id := range []int32{4, 8} {
			st.Servers[id] = registry.Server{ID: id, Owner: "1001", Fields: registry.Fields{SupportsExport: true, SupportsDeletion: true, ResourceVersion: uint64(id)}}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
func deletionFixture(t *testing.T) (*Service, Identity, Request) {
	t.Helper()
	s := fixture(t)
	enableMessages(t, s)
	v := link(t, s, "2001")
	ctx := context.Background()
	if e := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		if _, e := tx.Exec("INSERT INTO account_visits(pvid,server_id,first_at,last_at) VALUES(?,?,?,?)", v.PVID, 4, s.now().Unix(), s.now().Unix()); e != nil {
			return e
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	worlds, e := s.Servers(ctx)
	if e != nil {
		t.Fatal(e)
	}
	var r Request
	if e = s.change(ctx, func(st *State, tx *sql.Tx) error {
		var e error
		r, e = s.DataRequest(ctx, tx, st, "2001", "deletion", v.PVID, worlds)
		return e
	}); e != nil {
		t.Fatal(e)
	}
	return s, v, r
}
func TestServiceDeletionProjectionAndDurability(t *testing.T) {
	s, v, r := deletionFixture(t)
	ctx := context.Background()
	if _, e := s.Store.Lookup(ctx, v.PVID); e == nil {
		t.Fatal("account survived erasure")
	}
	// Reopen through a fresh SQLite connection: no in-memory queue state survives.
	var file string
	if e := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		var seq int
		var name string
		return tx.QueryRow("PRAGMA database_list").Scan(&seq, &name, &file)
	}); e != nil {
		t.Fatal(e)
	}
	reopened, e := storage.Open(file, bytes.Repeat([]byte{7}, 32))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { reopened.Close() })
	next := *s
	next.Store = reopened
	s = &next
	chat, e := outboxFor(s, "chat")
	if e != nil || len(chat) != 1 || chat[0].Subject != "2001" || chat[0].RequestID != r.ID {
		t.Fatal("lost chat work", e)
	}
	game, e := outboxFor(s, "game")
	if e != nil || len(game) != 1 || game[0].Subject != strconv.FormatUint(uint64(v.PVID), 10) {
		t.Fatal("wrong world projection", e)
	}
}

func outboxFor(s *Service, recipient string) (out []serviceMessage, err error) {
	err = s.serviceMessageChange(context.Background(), func(q *messageState) error {
		for _, m := range q.Events {
			if s.messageAuthorized(recipient, m) && m.ready(s.now()) {
				out = append(out, m)
			}
		}
		return nil
	})
	return
}

func TestServiceQueueMigration(t *testing.T) {
	var m serviceMessage
	if err := json.Unmarshal([]byte(`{"status":"leased","lease_until":"2027-01-02T00:00:00Z","worker":"old"}`), &m); err != nil {
		t.Fatal(err)
	}
	if m.ready(m.LeaseUntil.Add(-time.Second)) || !m.ready(m.LeaseUntil) {
		t.Fatal("legacy lease boundary")
	}
	for _, m.Status = range []string{"completed", "blocked", "cancelled"} {
		if m.ready(m.LeaseUntil) {
			t.Fatal(m.Status)
		}
	}
}

func TestServiceQueueRollbackAndPendingRetention(t *testing.T) {
	s := fixture(t)
	enableMessages(t, s)
	v := link(t, s, "2001")
	ctx := context.Background()
	worlds, _ := s.Servers(ctx)
	marker := errors.New("force rollback")
	e := s.change(ctx, func(st *State, tx *sql.Tx) error {
		if _, e := s.DataRequest(ctx, tx, st, "2001", "deletion", v.PVID, worlds); e != nil {
			return e
		}
		return marker
	})
	if !errors.Is(e, marker) {
		t.Fatal(e)
	}
	if _, e = s.Store.Lookup(ctx, v.PVID); e != nil {
		t.Fatal("account changes were not rolled back")
	}
	q, e := outboxFor(s, "chat")
	if e != nil || len(q) != 0 {
		t.Fatal("outbox escaped rollback")
	}
	s, _, _ = deletionFixture(t)
	later := s.now().Add(100 * 24 * time.Hour)
	s.Now = func() time.Time { return later }
	if e = s.CleanServiceMessages(ctx); e != nil {
		t.Fatal(e)
	}
	q, e = outboxFor(s, "chat")
	if e != nil || len(q) != 1 {
		t.Fatal("deletion inherited notice TTL", e)
	}
}
func serviceRequest(path, body, identity string) *http.Request {
	r := httptest.NewRequest("POST", "https://accounts/internal/services/v1/messages/"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	u, _ := url.Parse("spiffe://test/" + identity)
	cert := &x509.Certificate{URIs: []*url.URL{u}}
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
	return r
}

func TestRetiredDeliveryEndpoints(t *testing.T) {
	s := fixture(t)
	enableMessages(t, s)
	for _, path := range []string{"claim", "renew", "ack"} {
		w := httptest.NewRecorder()
		ServiceMessageHandler{Service: s}.ServeHTTP(w, serviceRequest(path, "{}", "chat"))
		if w.Code != 404 {
			t.Fatal(path, w.Code)
		}
	}
}
func TestServiceQueueGuestAndIncompleteHistory(t *testing.T) {
	s := fixture(t)
	enableMessages(t, s)
	ctx := context.Background()
	guest, e := s.Accounts.Register(ctx, "_SR")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		if _, e := tx.Exec("INSERT INTO account_visits(pvid,server_id,first_at,last_at) VALUES(?,?,?,?)", guest.Account.PVID, 8, s.now().Unix(), s.now().Unix()); e != nil {
			return e
		}
		_, e := tx.Exec("DELETE FROM account_coverage WHERE pvid=?", guest.Account.PVID)
		return e
	}); e != nil {
		t.Fatal(e)
	}
	if e = s.Unregister(ctx, guest.Account.PVID, guest.OTP); e != nil {
		t.Fatal(e)
	}
	if messages, e := outboxFor(s, "chat"); e != nil || len(messages) != 0 {
		t.Fatal("guest got synthetic Chat identity", e)
	}
	if messages, e := outboxFor(s, "other"); e != nil || len(messages) != 1 {
		t.Fatal("visited game missing", e)
	}
	if messages, e := outboxFor(s, "game"); e != nil || len(messages) != 0 {
		t.Fatal("history gap caused broad disclosure", e)
	}
	_, blocked, _, e := s.QueueSummary(ctx)
	if e != nil || blocked != 1 {
		t.Fatal("coverage gap not tracked", blocked, e)
	}
}

func TestServiceQueueCompletionRetentionAndAdminReview(t *testing.T) {
	s, _, _ := deletionFixture(t)
	ctx := context.Background()
	messages, e := outboxFor(s, "chat")
	if e != nil || len(messages) != 1 {
		t.Fatal(e)
	}
	m := messages[0]
	if e = s.serviceMessageChange(ctx, func(q *messageState) error {
		m.Status = "completed"
		m.Completed = s.now()
		q.Events[m.ID] = m
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	later := s.now().Add(31 * 24 * time.Hour)
	s.Now = func() time.Time { return later }
	// Retention still runs if subscriptions have been disabled/revoked.
	config := s.Messages
	s.Messages = nil
	if e = s.CleanServiceMessages(ctx); e != nil {
		t.Fatal(e)
	}
	s.Messages = config
	if e = s.serviceMessageChange(ctx, func(q *messageState) error {
		if _, ok := q.Events[m.ID]; ok {
			t.Fatal("completed payload survived expiry")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	h := ServiceMessageAdminHandler{Service: s, Identities: registry.Identities{"spiffe://test/admin": {"manage"}}}
	r := serviceRequest("claim", `{}`, "admin")
	r.URL.Path = "/internal/natara/v1/service-messages/list"
	r.Header.Set("X-Discord-User-ID", "2001")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("non-owner admin access", w.Code)
	}
	r.Header.Set("X-Discord-User-ID", "1001")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "subject") || strings.Contains(w.Body.String(), "discord_user_id") {
		t.Fatal("admin list leaks raw subjects")
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		}
	}
	if e = json.Unmarshal(w.Body.Bytes(), &list); e != nil || len(list.Data) == 0 {
		t.Fatal(e)
	}
	id := list.Data[0].ID
	r = serviceRequest("unused", `{"id":"`+id+`","action":"cancel","reason":"recipient_retired"}`, "admin")
	r.URL.Path = "/internal/natara/v1/service-messages/resolve"
	r.Header.Set("X-Discord-User-ID", "1001")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal("owner cancellation failed", w.Code, w.Body.String())
	}
	if messages, e := outboxFor(s, "game"); e != nil || len(messages) != 0 {
		t.Fatal("cancelled delivery still claimable", e)
	}
}

func TestServiceQueueEnqueueFailureRollsBackCredentials(t *testing.T) {
	s := fixture(t)
	enableMessages(t, s)
	ctx := context.Background()
	v := link(t, s, "2001")
	if e := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		return s.Store.WriteDocument(ctx, tx, "service-messages-v1", []byte(`{"events":null}`))
	}); e != nil {
		t.Fatal(e)
	}
	worlds, _ := s.Servers(ctx)
	if e := s.change(ctx, func(st *State, tx *sql.Tx) error {
		_, e := s.DataRequest(ctx, tx, st, "2001", "deletion", v.PVID, worlds)
		return e
	}); e == nil {
		t.Fatal("accepted erasure without a durable task")
	}
	if _, e := s.Accounts.VerifyCredential(ctx, "_SR", v.PVID, v.Token); e != nil {
		t.Fatal("queue failure erased credentials", e)
	}
	if _, e := s.Linked(ctx, "2001"); e != nil {
		t.Fatal("queue failure erased link", e)
	}
}
