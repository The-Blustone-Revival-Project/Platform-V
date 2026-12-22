// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/messagequeue"
	"blustone-platformv/internal/registry"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"time"
)

const gameErasure = "player.erasure_requested.v1"
const chatErasure = "discord_user.erasure_requested.v1"

// Subscriptions are local operator configuration, never supplied by a worker or
// a server-owner mutation. A stable recipient survives certificate rotation.
type MessageSubscriptions struct {
	Identities map[string]string         `json:"identities"`
	Services   map[string]MessageService `json:"services"`
}
type MessageService struct {
	Kind    string  `json:"kind"`
	App     string  `json:"app_code"`
	Servers []int32 `json:"server_ids"`
}

func ParseMessageSubscriptions(raw []byte, app string) (*MessageSubscriptions, error) {
	var c MessageSubscriptions
	if !registry.ValidJSON(raw) || decode(raw, &c) != nil || c.Identities == nil || c.Services == nil {
		return nil, errors.New("invalid_message_subscriptions")
	}
	worlds := map[int32]bool{}
	chats := 0
	for id, s := range c.Services {
		if len(id) < 1 || len(id) > 64 || s.App != app {
			return nil, errors.New("invalid_message_service")
		}
		for _, r := range id {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
				return nil, errors.New("invalid_message_service")
			}
		}
		switch s.Kind {
		case "chat":
			chats++
			if chats > 1 || len(s.Servers) != 0 {
				return nil, errors.New("invalid_chat_subscription")
			}
		case "game":
			if len(s.Servers) != 1 {
				return nil, errors.New("invalid_game_subscription")
			}
			for _, id := range s.Servers {
				if id <= 0 || worlds[id] {
					return nil, errors.New("ambiguous_game_subscription")
				}
				worlds[id] = true
			}
		default:
			return nil, errors.New("invalid_message_kind")
		}
	}
	for identity, id := range c.Identities {
		u, e := url.Parse(identity)
		if e != nil || u.Scheme != "spiffe" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, errors.New("invalid_message_identity")
		}
		if _, ok := c.Services[id]; !ok {
			return nil, errors.New("unknown_message_service")
		}
	}
	return &c, nil
}
func (c *MessageSubscriptions) Recipient(state *tls.ConnectionState) (string, bool) {
	if c == nil || state == nil || len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
		return "", false
	}
	recipient := ""
	for _, uri := range state.PeerCertificates[0].URIs {
		if id, ok := c.Identities[uri.String()]; ok {
			if recipient != "" && recipient != id {
				return "", false
			}
			recipient = id
		}
	}
	return recipient, recipient != ""
}

// Internal linkage stays encrypted in PV; it is never serialized to workers.
type serviceMessage struct {
	App        string    `json:"app_code"`
	ReviewedBy string    `json:"reviewed_by,omitempty"`
	ReviewedAt time.Time `json:"reviewed_at,omitempty"`
	ID         string    `json:"id"`
	RequestID  string    `json:"request_id"`
	Recipient  string    `json:"recipient"`
	Kind       string    `json:"type"`
	ServerID   int32     `json:"server_id,omitempty"`
	Subject    string    `json:"subject,omitempty"`
	Created    time.Time `json:"created_at"`
	Completed  time.Time `json:"completed_at,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	messagequeue.Lease
}
type messageState struct {
	Events map[string]serviceMessage `json:"events"`
}
type ServiceMessageDelivery struct {
	ID         string            `json:"id"`
	Kind       string            `json:"type"`
	Created    time.Time         `json:"created_at"`
	Payload    map[string]string `json:"payload"`
	LeaseUntil time.Time         `json:"lease_until"`
	LeaseToken string            `json:"lease_token"`
}

// ServiceProgress is private request status, not a worker message. It contains
// neither credential material nor the recipient's internal service identity.
type ServiceProgress struct {
	Audience string `json:"audience"`
	ServerID int32  `json:"server_id,omitempty"`
	Status   string `json:"status"`
	Reason   string `json:"reason,omitempty"`
}

func (s *Service) messageLease() time.Duration {
	if s.MessageLease > 0 {
		return s.MessageLease
	}
	return 2 * time.Minute
}
func (s *Service) messageRetention() time.Duration {
	if s.MessageRetention > 0 {
		return s.MessageRetention
	}
	return 30 * 24 * time.Hour
}
func (s *Service) messageTx(ctx context.Context, tx *sql.Tx, fn func(*messageState) error) error {
	b, e := s.Store.ReadDocument(ctx, tx, "service-messages-v1")
	if e != nil {
		return e
	}
	st := messageState{Events: map[string]serviceMessage{}}
	if len(b) > 0 {
		if e = json.Unmarshal(b, &st); e != nil {
			return e
		}
		if st.Events == nil {
			return errors.New("invalid_message_state")
		}
	}
	if e = fn(&st); e != nil {
		return e
	}
	b, e = json.Marshal(st)
	if e != nil {
		return e
	}
	return s.Store.WriteDocument(ctx, tx, "service-messages-v1", b)
}
func (s *Service) enqueueErasures(ctx context.Context, tx *sql.Tx, r *Request, actor string, history []Visit, coverageUnknown bool) error {
	if s.Messages == nil {
		return nil
	}
	return s.messageTx(ctx, tx, func(q *messageState) error {
		add := func(recipient, kind, subject string, world int32, reason string) error {
			id, e := messagequeue.Token()
			if e != nil {
				return e
			}
			m := serviceMessage{App: s.AccountsApp(), ID: id, RequestID: r.ID, Recipient: recipient, Kind: kind, Subject: subject, ServerID: world, Created: s.now(), Reason: reason, Lease: messagequeue.Lease{Status: "pending", Next: s.now()}}
			if reason != "" {
				m.Status = "blocked"
			}
			q.Events[id] = m
			return nil
		}
		if actor != "" {
			recipient := ""
			for id, c := range s.Messages.Services {
				if c.Kind == "chat" {
					recipient = id
				}
			}
			reason := ""
			if recipient == "" {
				reason = "recipient_unconfigured"
			}
			if e := add(recipient, chatErasure, actor, 0, reason); e != nil {
				return e
			}
		}
		// One task per world. Each game subscription is restricted to one world,
		// so a PVID-only payload has an unambiguous deletion scope.
		seen := map[int32]bool{}
		for _, v := range history {
			if seen[v.ServerID] {
				continue
			}
			seen[v.ServerID] = true
			recipient := ""
			for id, c := range s.Messages.Services {
				if c.Kind == "game" {
					for _, world := range c.Servers {
						if world == v.ServerID {
							recipient = id
						}
					}
				}
			}
			reason := ""
			if recipient == "" {
				reason = "recipient_unconfigured"
			}
			if e := add(recipient, gameErasure, strconv.FormatUint(uint64(r.PVID), 10), v.ServerID, reason); e != nil {
				return e
			}
		}
		if coverageUnknown {
			// Never disclose a PVID to unvisited services merely to fill a history gap.
			if e := add("", gameErasure, "", 0, "coverage_incomplete"); e != nil {
				return e
			}
		}
		r.Services = progress(q, r.ID)
		return nil
	})
}
func progress(q *messageState, request string) []ServiceProgress {
	out := []ServiceProgress{}
	for _, m := range q.Events {
		if m.RequestID == request {
			audience := "game"
			if m.Kind == chatErasure {
				audience = "chat"
			}
			status := m.Status
			if status == "leased" {
				status = "pending"
			}
			out = append(out, ServiceProgress{Audience: audience, ServerID: m.ServerID, Status: status, Reason: m.Reason})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Audience != out[j].Audience {
			return out[i].Audience < out[j].Audience
		}
		return out[i].ServerID < out[j].ServerID
	})
	return out
}
func (s *Service) serviceMessageChange(ctx context.Context, fn func(*messageState) error) error {
	return s.change(ctx, func(st *State, tx *sql.Tx) error {
		return s.messageTx(ctx, tx, func(q *messageState) error {
			if e := fn(q); e != nil {
				return e
			}
			for id, r := range st.Requests {
				if r.Kind == "deletion" {
					// Payload expiry must not erase a still-retained request's completion
					// receipt. Merge live status over the minimal prior progress snapshot.
					current := progress(q, id)
					for _, previous := range r.Services {
						found := false
						for _, v := range current {
							if v.Audience == previous.Audience && v.ServerID == previous.ServerID {
								found = true
								break
							}
						}
						if !found {
							current = append(current, previous)
						}
					}
					sort.Slice(current, func(i, j int) bool {
						if current[i].Audience != current[j].Audience {
							return current[i].Audience < current[j].Audience
						}
						return current[i].ServerID < current[j].ServerID
					})
					r.Services = current
					st.Requests[id] = r
				}
			}
			return nil
		})
	})
}
func (s *Service) ClaimServiceMessages(ctx context.Context, recipient string, limit int) ([]ServiceMessageDelivery, error) {
	out := []ServiceMessageDelivery{}
	if limit < 1 || limit > 100 {
		return nil, errors.New("invalid_claim")
	}
	if !s.messageRecipient(recipient) {
		return nil, errors.New("unknown_message_recipient")
	}
	e := s.serviceMessageChange(ctx, func(q *messageState) error {
		ids := []string{}
		for id, m := range q.Events {
			if m.Recipient == recipient {
				ids = append(ids, id)
			}
		}
		sort.Slice(ids, func(i, j int) bool {
			a, b := q.Events[ids[i]], q.Events[ids[j]]
			if a.Created.Equal(b.Created) {
				return a.ID < b.ID
			}
			return a.Created.Before(b.Created)
		})
		for _, id := range ids {
			m := q.Events[id]
			if !s.messageAuthorized(recipient, m) || !m.Ready(s.now()) {
				continue
			}
			lease, e := m.Claim(s.now(), s.messageLease(), time.Time{}, recipient)
			if e != nil {
				return e
			}
			q.Events[id] = m
			key := "pvid"
			if m.Kind == chatErasure {
				key = "discord_user_id"
			}
			out = append(out, ServiceMessageDelivery{ID: m.ID, Kind: m.Kind, Created: m.Created, Payload: map[string]string{key: m.Subject}, LeaseUntil: m.LeaseUntil, LeaseToken: lease})
			if len(out) >= limit {
				break
			}
		}
		return nil
	})
	return out, e
}
func (s *Service) messageRecipient(id string) bool {
	if s.Messages == nil {
		return false
	}
	_, ok := s.Messages.Services[id]
	return ok
}
func (s *Service) messageAuthorized(recipient string, m serviceMessage) bool {
	if !s.messageRecipient(recipient) || m.Recipient != recipient {
		return false
	}
	c := s.Messages.Services[recipient]
	if m.App != c.App || m.App != s.AccountsApp() {
		return false
	}
	if c.Kind == "chat" {
		return m.Kind == chatErasure
	}
	if m.Kind != gameErasure {
		return false
	}
	for _, world := range c.Servers {
		if world == m.ServerID {
			return true
		}
	}
	return false
}
func (s *Service) AckServiceMessage(ctx context.Context, recipient, id, token, outcome, reason string, retry time.Duration) (time.Time, error) {
	var until time.Time
	e := s.serviceMessageChange(ctx, func(q *messageState) error {
		m, ok := q.Events[id]
		// Hide cross-recipient existence. Configuration is checked again on every ack.
		if !ok || !s.messageAuthorized(recipient, m) {
			return sql.ErrNoRows
		}
		if outcome == "renew" {
			if e := m.Renew(s.now(), s.messageLease(), recipient, token); e != nil {
				return e
			}
			until = m.LeaseUntil
		} else {
			if outcome != "completed" && outcome != "retry" && outcome != "blocked" {
				return errors.New("invalid_message_outcome")
			}
			terminal := outcome != "retry"
			if m.Status == "blocked" && outcome == "blocked" && m.Reason != reason {
				return messagequeue.ErrConflict
			}
			if e := m.Ack(s.now(), recipient, token, outcome, retry, terminal); e != nil {
				return e
			}
			m.Reason = reason
			if outcome == "completed" && m.Completed.IsZero() {
				m.Completed = s.now()
			}
		}
		q.Events[id] = m
		return nil
	})
	return until, e
}
func (s *Service) CleanServiceMessages(ctx context.Context) error {
	return s.serviceMessageChange(ctx, func(q *messageState) error {
		for id, m := range q.Events {
			if (m.Status == "completed" || m.Status == "cancelled") && !s.now().Before(m.Completed.Add(s.messageRetention())) {
				delete(q.Events, id)
			}
		}
		return nil
	})
}

// QueueSummary emits only aggregate operational counts, never subjects or IDs.
func (s *Service) QueueSummary(ctx context.Context) (pending, blocked int, oldest time.Duration, err error) {
	err = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		raw, e := s.Store.ReadDocument(ctx, tx, "service-messages-v1")
		if e != nil {
			return e
		}
		if len(raw) == 0 {
			return nil
		}
		var q messageState
		if e = json.Unmarshal(raw, &q); e != nil {
			return e
		}
		for _, m := range q.Events {
			if m.Status == "pending" || m.Status == "leased" {
				pending++
			}
			if m.Status == "blocked" {
				blocked++
			}
			if m.Status == "pending" || m.Status == "leased" || m.Status == "blocked" {
				age := s.now().Sub(m.Created)
				if age > oldest {
					oldest = age
				}
			}
		}
		return nil
	})
	return
}
