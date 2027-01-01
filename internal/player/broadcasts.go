// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"

	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

func (p *NoticePublisher) SetBroadcastEndpoint() {
	p.endpoint = strings.TrimSuffix(p.endpoint, "/v1/notification/submit") + "/v1/broadcast/submit"
}

const (
	broadcastInterval = 15 * time.Second
	recoveryDelay     = 5 * time.Minute
)

// Only public world events belong here. Never project a player's entry denial
// into a guild announcement. Keep one current transition per world on retry.
type worldBroadcast struct {
	Offline      bool      // Announced state. Keep one outage open through brief recoveries.
	HealthySince time.Time `json:",omitzero"`
	LastHealthy  time.Time `json:",omitzero"`
	Incident     uint64    `json:",omitempty"`
	Reminder     string
	Pending      string
	Key          string
	Created      time.Time
}

// Delay only the public recovery. Keep the previous outage open through
// short healthy stretches, including across a worker restart.
func (prev worldBroadcast) observe(now time.Time, offline bool, h registry.Health, policy registry.HealthPolicy) worldBroadcast {
	next := prev
	next.Offline = offline
	next.HealthySince, next.LastHealthy, next.Incident = time.Time{}, time.Time{}, 0
	if offline || !prev.Offline {
		return next
	}
	next.Offline = true
	maxAge := time.Duration(policy.IntervalSeconds+policy.TimeoutSeconds)*time.Second + broadcastInterval
	if h.Failures != 0 || (h.CheckedAt != nil && now.Sub(*h.CheckedAt) > maxAge) {
		return next
	}
	// A worker outage or a fresh health incident between samples cannot
	// count towards uninterrupted uptime.
	since := prev.HealthySince
	if since.IsZero() || h.Incident != prev.Incident || now.Before(prev.LastHealthy) || now.Sub(prev.LastHealthy) > 3*broadcastInterval {
		since = now
	}
	if now.Sub(since) >= recoveryDelay {
		next.Offline = false
	} else {
		next.HealthySince, next.LastHealthy, next.Incident = since, now, h.Incident
	}
	return next
}

func (s *Service) broadcastState(ctx context.Context, change func(map[int32]worldBroadcast) error) error {
	const name = "world-broadcasts-v1"
	return s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		old, e := s.Store.ReadDocument(ctx, tx, name)
		if e != nil {
			return e
		}
		state := map[int32]worldBroadcast{}
		if len(old) > 0 {
			if e = json.Unmarshal(old, &state); e != nil {
				return e
			}
		}
		if e = change(state); e != nil {
			return e
		}
		raw, e := json.Marshal(state)
		if e != nil || bytes.Equal(old, raw) {
			return e
		}
		return s.Store.WriteDocument(ctx, tx, name, raw)
	})
}

func (s *Service) broadcastTick(ctx context.Context) error {
	worlds, err := s.Servers(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	pending := map[int32]worldBroadcast{}
	err = s.broadcastState(ctx, func(state map[int32]worldBroadcast) error {
		for id := range state {
			if v, ok := worlds.Servers[id]; !ok || v.Disabled || v.Erased {
				delete(state, id)
			}
		}
		for id, v := range worlds.Servers {
			if v.Disabled || v.Erased {
				continue
			}
			prev, known := state[id]
			offline := v.ClientState(now) == 5
			next := prev.observe(now, offline, v.Health, worlds.Settings.Health)
			kind := ""
			if known && prev.Offline != next.Offline {
				kind = "maintenance_completed"
				if offline {
					kind = "maintenance_started"
				}
			}
			when := ""
			if start := v.MaintenanceStartsAt; !offline && start != nil && now.Before(*start) && !now.Before(start.Add(-s.reminderLead())) {
				when = start.UTC().Format(time.RFC3339)
			}
			if prev.Reminder != when {
				if next.Pending == "maintenance_reminder" {
					next.Pending = ""
				}
				if when != "" && kind == "" {
					kind = "maintenance_reminder"
				}
				next.Reminder = when
			}
			if kind != "" {
				key, e := token()
				if e != nil {
					return e
				}
				next.Pending, next.Created, next.Key = kind, now, key
			}
			if next.Pending != "" {
				if !now.Before(next.Created.Add(s.notificationTTL())) {
					next.Pending = ""
				} else if offline || next.Pending != "maintenance_started" {
					// Pause outage retries during recovery. Reuse the same key
					// if the world drops again before the notice expires.
					pending[id] = next
				}
			}
			state[id] = next
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Publish outside the transaction. Reuse the ID and time after an ambiguous response.
	var failure error
	for id, item := range pending {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		payload := map[string]string{"type": "notification.broadcast.v1", "kind": item.Pending, "server_id": strconv.Itoa(int(id))}
		if item.Pending == "maintenance_reminder" {
			payload["maintenance_starts_at"] = item.Reminder
		}
		data, e := json.Marshal(map[string]any{"payload": payload, "at": item.Created.UTC(), "ttl_seconds": int64(s.notificationTTL() / time.Second)})
		if e != nil {
			return e
		}
		if e = s.BroadcastPublisher.post(ctx, item.Key, data); e != nil {
			failure = errors.New("broadcast queue unavailable")
			continue
		}
		if e = s.broadcastState(ctx, func(state map[int32]worldBroadcast) error {
			if current := state[id]; current.Key == item.Key {
				current.Pending = ""
				state[id] = current
			}
			return nil
		}); e != nil {
			return e
		}
	}
	return failure
}
