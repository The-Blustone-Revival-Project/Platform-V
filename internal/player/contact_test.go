// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const validContact = `{"email":"sender@example.org","message":"Private help needed"}`

func contactPost(s *Service, n int, origin, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", s.PublicURL+"/web-api/contact", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", fmt.Sprintf("%032x", n))
	req.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	Public{Service: s}.ServeHTTP(w, req)
	return w
}
func TestSupportDelivery(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	now := noticeClock(s)
	if err := s.ConfigurePVSupport("1001"); err == nil {
		t.Fatal("missing broker")
	}
	var attempts []string
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/v1/pv-support-email/submit" {
			t.Error(r.URL.Path)
		}
		attempts = append(attempts, string(b))
		if len(attempts) == 1 {
			w.WriteHeader(503)
			return
		}
		var job struct {
			Payload map[string]string
			Expires time.Time `json:"expires_at"`
		}
		if json.Unmarshal(b, &job) != nil || job.Payload["reply_to"] != "sender@example.org" || job.Payload["message"] != "Private help needed" || job.Payload["reference"] != r.Header.Get("Idempotency-Key") || !job.Expires.Equal(now.AddDate(1, 0, 0)) {
			t.Error("incorrect email")
		}
		io.WriteString(w, `{"id":"ok"}`)
	}))
	defer broker.Close()
	s.Privacy = &PrivacyQueues{producer: &privacyClient{broker.Client(), broker.URL + "/v1/"}}
	s.Publisher = &NoticePublisher{}
	if s.ConfigurePVSupport("1001,1001") == nil || s.ConfigurePVSupport("bad") == nil {
		t.Fatal("invalid assignment")
	}
	if e := s.ConfigurePVSupport("1001, 2002"); e != nil {
		t.Fatal(e)
	}
	result := contactPost(s, 1, s.PublicURL, validContact)
	var receipt map[string]string
	if result.Code != 202 || json.Unmarshal(result.Body.Bytes(), &receipt) != nil || len(receipt["reference"]) != 16 || len(receipt) != 2 {
		t.Fatal(result)
	}
	if replay := contactPost(s, 1, s.PublicURL, validContact); replay.Body.String() != result.Body.String() {
		t.Fatal("lost receipt")
	}
	if contactPost(s, 1, s.PublicURL, strings.Replace(validContact, "Private", "More", 1)).Code != 409 {
		t.Fatal("reused request key")
	}
	events, e := s.nextNotices(ctx, 5)
	if e != nil || len(events) != 2 || events[0].Recipient == events[1].Recipient {
		t.Fatal(e, events)
	}
	for _, n := range events {
		var wire struct {
			Payload map[string]string `json:"payload"`
		}
		received := make(chan bool, 1)
		broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			received <- json.NewDecoder(r.Body).Decode(&wire) == nil && r.Header.Get("Idempotency-Key") == n.ID
			io.WriteString(w, `{"id":"job"}`)
		}))
		publisher := NoticePublisher{client: broker.Client(), endpoint: broker.URL}
		err := publisher.submit(ctx, n)
		broker.Close()
		if err != nil || !<-received {
			t.Fatal("invalid support submission", err)
		}
		p := wire.Payload
		if len(p) != 5 || p["kind"] != "pv_support_received" || p["reference"] != receipt["reference"] || p["recipient_discord_id"] != n.Recipient {
			t.Fatal("unexpected DM fields")
		}
		decision, e := s.authorizeNotice(ctx, n.ID)
		if e != nil || decision["allowed"] != true {
			t.Fatal(e, decision)
		}
	}
	delete(s.PVSupportRecipients, events[0].Recipient)
	decision, e := s.authorizeNotice(ctx, events[0].ID)
	if e != nil || decision["allowed"] != false {
		t.Fatal("stale grant")
	}
	if s.relaySupport(ctx) == nil || s.relaySupport(ctx) != nil || s.relaySupport(ctx) != nil || len(attempts) != 2 || attempts[0] != attempts[1] {
		t.Fatal("retry mismatch")
	}
	check := func(count int) {
		t.Helper()
		if e := s.supportTx(ctx, func(_ *sql.Tx, entries map[string]supportReceipt) error {
			if len(entries) != count {
				t.Error("incorrect retention")
			}
			for _, item := range entries {
				if item.Pending != nil {
					t.Error("content retained")
				}
			}
			return nil
		}); e != nil {
			t.Fatal(e)
		}
	}
	check(1)
	*now = now.Add(24 * time.Hour)
	check(0)
	if contactPost(s, 2, s.PublicURL, validContact).Code != 202 {
		t.Fatal("second request")
	}
	*now = now.AddDate(1, 0, 0)
	if s.relaySupport(ctx) != nil || len(attempts) != 2 {
		t.Fatal("expired mail relayed")
	}
	check(0)
}

func TestContactIntake(t *testing.T) {
	s := fixture(t)
	if contactPost(s, 0, s.PublicURL, validContact).Code != 503 {
		t.Fatal("disabled")
	}
	s.PVSupportRecipients = map[string]bool{"1001": true}
	if contactPost(s, 0, "https://other.invalid", validContact).Code != 403 {
		t.Fatal("wrong origin")
	}
	for _, body := range []string{validContact + "{}", `{"email":"a@example.org\r\nBcc: b@example.org","message":"x"}`, `{"email":"a@example.org","message":" "}`, strings.Replace(validContact, "Private", strings.Repeat("a", 4001), 1), strings.Replace(validContact, "}", `,"recipient":"1002"}`, 1)} {
		if contactPost(s, 0, s.PublicURL, body).Code != 400 {
			t.Fatal("invalid input")
		}
	}
	for i := range 3 {
		if contactPost(s, i, s.PublicURL, validContact).Code != 202 {
			t.Fatal("valid input")
		}
	}
	if contactPost(s, 4, s.PublicURL, validContact).Code != 429 {
		t.Fatal("rate limit")
	}
}
