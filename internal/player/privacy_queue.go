// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Each client has a separate queue identity. Only the erasure consumer can
// publish recipient-specific work. Export bytes stay in encrypted PV storage.
type PrivacyQueues struct{ producer, export, deletion *privacyClient }
type privacyClient struct {
	client *http.Client
	base   string
}

func NewPrivacyQueues(origin, ca string, get func(string) string) (*PrivacyQueues, error) {
	q := new(PrivacyQueues)
	for role, dest := range map[string]**privacyClient{"PV": &q.producer, "EXPORT": &q.export, "ERASURE": &q.deletion} {
		prefix := "ACCOUNT_QUEUE_" + role
		transport, err := NewNoticePublisher(origin, ca, get(prefix+"_CERT"), get(prefix+"_KEY"))
		if err != nil {
			return nil, err
		}
		*dest = &privacyClient{transport.client, strings.TrimSuffix(origin, "/") + "/v1/"}
	}
	return q, nil
}

type queueReply struct {
	ID, Lease, State string
	Payload          map[string]string
}

var queueID = regexp.MustCompile("^[A-Za-z0-9_-]{1,128}$")

func (p *privacyClient) call(ctx context.Context, path, key string, body any) (v queueReply, err error) {
	method := "GET"
	var data []byte
	if body != nil {
		method = "POST"
		data, err = json.Marshal(body)
		if err != nil {
			return
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, p.base+path, bytes.NewReader(data))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	res, err := p.client.Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	if res.StatusCode == 204 && (strings.HasSuffix(path, "/claim") || strings.Contains(path, "/jobs/")) {
		return
	}
	if res.StatusCode != 200 {
		return v, fmt.Errorf("queue status %d", res.StatusCode)
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 72<<10)).Decode(&v)
	if err == nil && !queueID.MatchString(v.ID) {
		err = errors.New("invalid queue receipt")
	}
	return
}
func (p *privacyClient) submit(ctx context.Context, name, key string, payload map[string]string) (string, error) {
	v, e := p.call(ctx, name+"/submit", key, map[string]any{"payload": payload, "max_attempts": 30})
	return v.ID, e
}
func (s *Service) privacyTick(ctx context.Context) error {
	// Snapshot the two durable outboxes, then release SQLite before any HTTP.
	var requests []Request
	var events []serviceMessage
	err := s.change(ctx, func(st *State, tx *sql.Tx) error {
		for _, r := range st.Requests {
			if (r.Kind == "deletion" || r.Kind == "export") && (r.PVStatus == "pending" || r.PVStatus == "scheduled") && r.Job == "" {
				requests = append(requests, r)
			}
		}
		b, e := s.Store.ReadDocument(ctx, tx, "service-messages-v1")
		if e != nil || len(b) == 0 {
			return e
		}
		var messages messageState
		if e = json.Unmarshal(b, &messages); e != nil {
			return e
		}
		for _, m := range messages.Events {
			if m.ready(s.now()) && s.messageAuthorized(m.Recipient, m) {
				events = append(events, m)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Bound backlog work per pass. A failed destination must not block other consumers.
	for _, r := range requests[:min(len(requests), 8)] {
		action := "export"
		if r.Kind == "deletion" {
			action = "delete"
		}
		body := map[string]any{"payload": map[string]string{"type": "account." + action + ".v1", "request_id": r.ID}, "max_attempts": 30}
		if r.DeleteAt != nil {
			body["at"] = r.DeleteAt.UTC()
		}
		receipt, e := s.Privacy.producer.call(ctx, "account-"+action+"/submit", r.ID, body)
		id := receipt.ID
		if e == nil {
			e = s.change(ctx, func(st *State, _ *sql.Tx) error {
				current, ok := st.Requests[r.ID]
				if ok && current.Job == "" {
					current.Job = id
					st.Requests[r.ID] = current
				}
				return nil
			})
		}
		err = errors.Join(err, e)
	}
	err = errors.Join(err, s.revokeChat(ctx), s.consumePrivacy(ctx, "delete", s.Privacy.deletion), s.consumePrivacy(ctx, "export", s.Privacy.export))
	err = errors.Join(err, s.collectExports(ctx))
	for _, m := range events[:min(len(events), 12)] {
		err = errors.Join(err, s.relayErasure(ctx, m))
	}
	return err
}
func (s *Service) consumePrivacy(ctx context.Context, action string, c *privacyClient) error {
	name := "account-" + action
	job, e := c.call(ctx, name+"/claim", "", map[string]int{"lease_seconds": 300})
	if e != nil || job.ID == "" {
		return e
	}
	id := job.Payload["request_id"]
	if len(job.Payload) != 2 || job.Payload["type"] != "account."+action+".v1" || len(id) != 43 || !queueID.MatchString(id) || job.Lease == "" {
		return errors.New("invalid account job")
	}
	if action == "delete" {
		e = s.completeDeletion(ctx, id)
	} else {
		e = s.change(ctx, func(st *State, _ *sql.Tx) error {
			r, ok := st.Requests[id]
			// A duplicate or an export revoked by deletion must never regenerate data.
			if !ok || r.Kind != "export" || r.PVStatus != "pending" {
				return nil
			}
			if r.Collection != nil {
				r.Collection.Started = true
			}
			if err := s.finalizeExport(st, &r); err != nil {
				return err
			}
			st.Requests[id] = r
			return nil
		})
	}
	outcome := "ack"
	if e != nil {
		outcome = "retry"
	}
	_, finish := c.call(ctx, name+"/jobs/"+job.ID+"/"+outcome, "", map[string]string{"lease": job.Lease})
	return errors.Join(e, finish)
}
func (s *Service) relayErasure(ctx context.Context, m serviceMessage) error {
	name := "account-delete-chat"
	payload := map[string]string{"type": m.Kind}
	if m.Kind == chatErasure {
		payload["discord_user_id"] = m.Subject
		payload["event_id"] = m.ID
		payload["created_at"] = m.Created.UTC().Format(time.RFC3339Nano)
	} else {
		name = "account-delete-world-" + strconv.Itoa(int(m.ServerID))
		if m.Role != "" {
			name = "account-delete-" + lifecycleRoute(m.Role, m.ServerID)
		}
		if m.Kind == gameChatErasure {
			name = "account-delete-game-chat"
		}
		payload["pvid"] = m.Subject
	}
	client := s.Privacy.deletion
	if m.Job == "" {
		// Freeze the destination before sending. A timeout may mean the broker
		// committed the job, so a local cancellation can no longer be promised.
		if !m.Sending {
			if err := s.serviceMessageChange(ctx, func(q *messageState) error {
				v, ok := q.Events[m.ID]
				if !ok || !v.ready(s.now()) || v.Recipient != m.Recipient || v.Job != "" {
					return errors.New("erasure changed")
				}
				v.Status = "pending"
				v.Sending = true
				q.Events[m.ID] = v
				return nil
			}); err != nil {
				return err
			}
		}
		id, e := client.submit(ctx, name, m.ID, payload)
		if e != nil {
			return e
		}
		return s.serviceMessageChange(ctx, func(q *messageState) error {
			v, ok := q.Events[m.ID]
			if ok && v.Job == "" {
				v.Job = id
				q.Events[m.ID] = v
			}
			return nil
		})
	}
	receipt, e := client.call(ctx, name+"/receipts/"+m.Job, "", nil)
	if e != nil {
		return e
	}
	if receipt.ID != m.Job {
		return errors.New("receipt mismatch")
	}
	switch receipt.State {
	case "done":
		return s.serviceMessageChange(ctx, func(q *messageState) error {
			v, ok := q.Events[m.ID]
			if ok && v.Job == m.Job && v.Status == "pending" {
				v.Status = "completed"
				v.Completed = s.now()
				v.Subject = ""
				q.Events[m.ID] = v
			}
			return nil
		})
	case "leased", "waiting":
		return nil
	default:
		return errors.New("erasure needs operator review")
	}
}
