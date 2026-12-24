// SPDX-License-Identifier: GPL-3.0-only
package player

import (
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

// Only public world events belong here. Never project a player's entry denial
// into a guild announcement. Keep one current transition per world on retry.
type worldBroadcast struct {
	Offline  bool
	Reminder string
	Pending  string
	Key      string
	Created  time.Time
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
			next := prev
			next.Offline = offline
			kind := ""
			if known && prev.Offline != offline {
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
				if now.Before(next.Created.Add(s.notificationTTL())) {
					pending[id] = next
				} else {
					next.Pending = ""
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
