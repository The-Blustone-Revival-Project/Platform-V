// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"

	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBroadcastRecoveryNeedsFreshHealth(t *testing.T) {
	now := time.Unix(1800000000, 0)
	policy := registry.HealthPolicy{IntervalSeconds: 30, TimeoutSeconds: 5}
	prev := worldBroadcast{Offline: true, HealthySince: now.Add(-5 * time.Minute), LastHealthy: now.Add(-15 * time.Second)}
	stale := now.Add(-time.Minute)
	for _, h := range []registry.Health{{Failures: 1}, {CheckedAt: &stale}, {Incident: 1}} {
		next := prev.observe(now, false, h, policy)
		if !next.Offline || next.HealthySince.Before(now) && !next.HealthySince.IsZero() {
			t.Fatal("unverified uptime counted toward recovery", next)
		}
	}
}

func TestBroadcastMaintenanceTransitions(t *testing.T) {
	s := fixture(t)
	now := noticeClock(s)
	ctx := context.Background()
	var kinds, keys []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var job struct {
			Payload map[string]string `json:"payload"`
			TTL     int               `json:"ttl_seconds"`
		}
		if r.URL.Path != "/v1/broadcast/submit" || json.NewDecoder(r.Body).Decode(&job) != nil || job.TTL != 300 || job.Payload["server_id"] != "4" || job.Payload["type"] != "notification.broadcast.v1" || job.Payload["recipient_discord_id"] != "" {
			t.Error("bad public payload")
		}
		kinds = append(kinds, job.Payload["kind"])
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		if len(keys) == 1 {
			w.WriteHeader(503)
			return
		}
		w.Write([]byte(`{"id":"success"}`))
	}))
	defer server.Close()
	s.BroadcastPublisher = &NoticePublisher{server.Client(), server.URL + "/v1/notification/submit"}
	s.BroadcastPublisher.SetBroadcastEndpoint()
	tick := func() {
		t.Helper()
		if err := s.broadcastTick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	notificationWorld(t, s, nil)
	tick()
	if len(keys) != 0 {
		t.Fatal("baseline caused a broadcast")
	}
	start := now.Add(time.Hour)
	notificationWorld(t, s, &start)
	if err := s.broadcastTick(ctx); err == nil {
		t.Fatal("missed failed publication")
	}
	tick()
	tick()
	*now = start
	tick()
	tick()
	// A brief recovery must not close the incident or cause a second
	// maintenance_started when the world drops again.
	notificationWorld(t, s, nil)
	tick()
	for range 19 {
		*now = now.Add(15 * time.Second)
		tick()
	}
	notificationWorld(t, s, &start)
	tick()
	notificationWorld(t, s, nil)
	tick()
	*now = now.Add(6 * time.Minute) // no observations while the worker was offline
	tick()
	for range 19 {
		*now = now.Add(15 * time.Second)
		tick()
	}
	if len(keys) != 3 {
		t.Fatal("premature or duplicate broadcast", kinds)
	}
	*now = now.Add(15 * time.Second)
	tick()
	tick()
	if len(keys) != 4 || keys[0] == "" || keys[0] != keys[1] || keys[1] == keys[2] || kinds[1] != "maintenance_reminder" || kinds[2] != "maintenance_started" || kinds[3] != "maintenance_completed" {
		t.Fatal(kinds, keys)
	}
}
