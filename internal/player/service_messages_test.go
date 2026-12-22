// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/messagequeue"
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
	"strings"
	"sync"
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
	chat, e := s.ClaimServiceMessages(ctx, "chat", 20)
	if e != nil || len(chat) != 1 {
		t.Fatalf("chat claim %v %v", chat, e)
	}
	game, e := s.ClaimServiceMessages(ctx, "game", 20)
	if e != nil || len(game) != 1 {
		t.Fatalf("game claim %v %v", game, e)
	}
	if chat[0].Payload["discord_user_id"] != "2001" || len(chat[0].Payload) != 1 || len(game[0].Payload) != 1 || game[0].Payload["pvid"] == "" {
		t.Fatal("invalid audience projection")
	}
	b, _ := json.Marshal(chat[0])
	if bytes.Contains(b, []byte("pvid")) || bytes.Contains(b, []byte("request_id")) || chat[0].ID == game[0].ID {
		t.Fatal("cross-audience metadata leak")
	}
	other, e := s.ClaimServiceMessages(ctx, "other", 20)
	if e != nil || len(other) != 0 {
		t.Fatal("unvisited game received account")
	}
	if _, e = s.AckServiceMessage(ctx, "other", game[0].ID, game[0].LeaseToken, "completed", "", 0); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("cross-service ack", e)
	}
	for _, d := range chat {
		if _, e = s.AckServiceMessage(ctx, "chat", d.ID, d.LeaseToken, "completed", "", 0); e != nil {
			t.Fatal(e)
		}
		if _, e = s.AckServiceMessage(ctx, "chat", d.ID, d.LeaseToken, "completed", "", 0); e != nil {
			t.Fatal("duplicate ack", e)
		}
	}
	if e = s.change(ctx, func(st *State, _ *sql.Tx) error {
		found := false
		for _, p := range st.Requests[r.ID].Services {
			if p.Audience == "chat" && p.Status == "completed" {
				found = true
			}
		}
		if !found {
			t.Fatal("completion missing in request")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	// Claimed token hashes only, never plaintext tokens, are persisted.
	if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		b, e := s.Store.ReadDocument(ctx, tx, "service-messages-v1")
		if bytes.Contains(b, []byte(game[0].LeaseToken)) {
			t.Fatal("plaintext lease persisted")
		}
		return e
	}); e != nil {
		t.Fatal(e)
	}
}
func TestServiceQueueConcurrentLeaseAndStaleToken(t *testing.T) {
	s, _, _ := deletionFixture(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	results := make(chan []ServiceMessageDelivery, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, e := s.ClaimServiceMessages(ctx, "game", 20)
			if e != nil {
				t.Error(e)
			}
			results <- v
		}()
	}
	wg.Wait()
	close(results)
	var first ServiceMessageDelivery
	count := 0
	for v := range results {
		count += len(v)
		if len(v) > 0 {
			first = v[0]
		}
	}
	if count != 1 {
		t.Fatalf("duplicate concurrent delivery %d", count)
	}
	later := s.now().Add(s.messageLease() + time.Second)
	s.Now = func() time.Time { return later }
	next, e := s.ClaimServiceMessages(ctx, "game", 20)
	if e != nil || len(next) != 1 {
		t.Fatal(next, e)
	}
	if first.LeaseToken == next[0].LeaseToken {
		t.Fatal("reused lease")
	}
	if _, e = s.AckServiceMessage(ctx, "game", first.ID, first.LeaseToken, "completed", "", 0); !errors.Is(e, messagequeue.ErrConflict) {
		t.Fatal("stale ack", e)
	}
	until, e := s.AckServiceMessage(ctx, "game", next[0].ID, next[0].LeaseToken, "renew", "", 0)
	if e != nil || !until.Equal(later.Add(s.messageLease())) {
		t.Fatal(until, e)
	}
	delete(s.Messages.Identities, "spiffe://test/game")
	req := serviceRequest("claim", `{}`, "game")
	w := httptest.NewRecorder()
	ServiceMessageHandler{Service: s}.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal("revoked cert accepted", w.Code)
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
	q, e := s.ClaimServiceMessages(ctx, "chat", 20)
	if e != nil || len(q) != 0 {
		t.Fatal("outbox escaped rollback")
	}
	s, _, _ = deletionFixture(t)
	later := s.now().Add(100 * 24 * time.Hour)
	s.Now = func() time.Time { return later }
	if e = s.CleanServiceMessages(ctx); e != nil {
		t.Fatal(e)
	}
	q, e = s.ClaimServiceMessages(ctx, "chat", 20)
	if e != nil || len(q) != 1 {
		t.Fatal("deletion inherited notice TTL", e)
	}
	if _, e = s.AckServiceMessage(ctx, "chat", q[0].ID, q[0].LeaseToken, "blocked", "retained_evidence", 0); e != nil {
		t.Fatal(e)
	}
	// Completed jobs expire; blocked work does not silently become completed.
	if e = s.CleanServiceMessages(ctx); e != nil {
		t.Fatal(e)
	}
	q, e = s.ClaimServiceMessages(ctx, "chat", 20)
	if e != nil || len(q) != 0 {
		t.Fatal("blocked work claimed")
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

func TestServiceQueueHTTPAndSubscriptions(t *testing.T) {
	s, _, _ := deletionFixture(t)
	h := ServiceMessageHandler{Service: s}
	for _, tc := range []struct {
		body, identity string
		status         int
	}{
		{`{"limit":1}`, "chat", 200},
		{`{"limit":1,"recipient":"chat"}`, "game", 400},
		{`{"limit":1,"limit":2}`, "game", 400},
		{`{"limit":101}`, "chat", 400},
		{`{}`, "unregistered", 403},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, serviceRequest("claim", tc.body, tc.identity))
		if w.Code != tc.status {
			t.Errorf("%s %s -> %d %s", tc.identity, tc.body, w.Code, w.Body.String())
		}
	}
	r := serviceRequest("claim", `{}`, "game")
	r.TLS.VerifiedChains = nil
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("unverified TLS accepted")
	}
	for _, raw := range []string{
		strings.Replace(subscriptionJSON, `"app_code":"_SR"`, `"app_code":"wrong"`, 1),
		strings.Replace(subscriptionJSON, `"server_ids":[4]`, `"server_ids":[4,5]`, 1),
		strings.Replace(subscriptionJSON, `"server_ids":[8]`, `"server_ids":[4]`, 1),
		strings.Replace(subscriptionJSON, `"kind":"chat"`, `"kind":"other"`, 1),
	} {
		if _, e := ParseMessageSubscriptions([]byte(raw), "_SR"); e == nil {
			t.Fatal("bad subscriptions accepted", raw)
		}
	}
	// Multi-SAN identities cannot select between two recipients.
	r = serviceRequest("claim", `{}`, "game")
	u, _ := url.Parse("spiffe://test/chat")
	r.TLS.PeerCertificates[0].URIs = append(r.TLS.PeerCertificates[0].URIs, u)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("ambiguous identity accepted")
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
	if messages, e := s.ClaimServiceMessages(ctx, "chat", 20); e != nil || len(messages) != 0 {
		t.Fatal("guest got synthetic Chat identity", e)
	}
	if messages, e := s.ClaimServiceMessages(ctx, "other", 20); e != nil || len(messages) != 1 {
		t.Fatal("visited game missing", e)
	}
	if messages, e := s.ClaimServiceMessages(ctx, "game", 20); e != nil || len(messages) != 0 {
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
	messages, e := s.ClaimServiceMessages(ctx, "chat", 20)
	if e != nil || len(messages) != 1 {
		t.Fatal(e)
	}
	m := messages[0]
	if _, e = s.AckServiceMessage(ctx, "chat", m.ID, m.LeaseToken, "completed", "", 0); e != nil {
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
	if _, e = s.AckServiceMessage(ctx, "chat", m.ID, m.LeaseToken, "completed", "", 0); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("completed payload survived expiry", e)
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
	if messages, e := s.ClaimServiceMessages(ctx, "game", 20); e != nil || len(messages) != 0 {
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
