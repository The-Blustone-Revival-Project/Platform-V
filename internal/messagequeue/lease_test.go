// SPDX-License-Identifier: GPL-3.0-only
package messagequeue

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestLeaseLegacyPersistenceAndTerminalIdempotency(t *testing.T) {
	now := time.Now().UTC()
	oldToken := "old-notice-claim-token"
	raw := `{"status":"leased","attempts":1,"worker":"old-worker","lease_hash":"` + Hash(oldToken) + `","lease_until":"` + now.Add(time.Minute).Format(time.RFC3339Nano) + `"}`
	var l Lease
	if e := json.Unmarshal([]byte(raw), &l); e != nil {
		t.Fatal(e)
	}
	if e := l.Ack(now, "old-worker", oldToken, "delivered", 0, true); e != nil {
		t.Fatal("legacy notification lease lost", e)
	}
	if e := l.Ack(now.Add(time.Hour), "old-worker", oldToken, "delivered", 0, true); e != nil {
		t.Fatal("duplicate terminal ack", e)
	}
	if e := l.Ack(now, "old-worker", oldToken, "undeliverable", 0, true); !errors.Is(e, ErrConflict) {
		t.Fatal("terminal change accepted", e)
	}
}
func TestLeaseDeadlineAndRetry(t *testing.T) {
	now := time.Now().UTC()
	l := Lease{Status: "pending", Next: now}
	deadline := now.Add(time.Second)
	token, e := l.Claim(now, time.Minute, deadline, "a")
	if e != nil || !l.LeaseUntil.Equal(deadline) {
		t.Fatal(l, e)
	}
	b, _ := json.Marshal(l)
	if strings.Contains(string(b), token) {
		t.Fatal("persisted raw token")
	}
	if e = l.Renew(deadline, time.Minute, "a", token); !errors.Is(e, ErrConflict) {
		t.Fatal("expired renewal", e)
	}
	if e = l.Ack(now, "a", token, "retry", time.Hour, false); e != nil {
		t.Fatal(e)
	}
	if l.Status != "pending" || l.Worker != "" || l.LeaseHash != "" || l.Next.Before(now.Add(time.Hour)) {
		t.Fatal(l)
	}
	if _, e = l.Claim(now, time.Minute, time.Time{}, "b"); !errors.Is(e, ErrConflict) {
		t.Fatal("ignored retry backoff", e)
	}
}
