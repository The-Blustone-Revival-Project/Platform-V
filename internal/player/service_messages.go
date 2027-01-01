// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/exportsign"
	"blustone-platformv/internal/registry"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"time"
)

const gameErasure = "player.erasure_requested.v1"
const gameChatErasure = "game_chat.erase.v1"
const chatErasure = "discord_user.erasure_requested.v1"

// Subscriptions are local operator configuration, never supplied by a worker or
// a server-owner mutation. A stable recipient survives certificate rotation.
type MessageSubscriptions struct {
	Identities map[string]string         `json:"identities"`
	Services   map[string]MessageService `json:"services"`
}

// A world-service receives only requests for its configured world. Role
// identifies the queue pair independently of certificate rotation.

type MessageService struct {
	Role     string  `json:"role,omitempty"`
	Erasures bool    `json:"erasures,omitempty"`
	Exports  bool    `json:"exports,omitempty"`
	Kind     string  `json:"kind"`
	App      string  `json:"app_code"`
	Servers  []int32 `json:"server_ids"`
}

func ParseMessageSubscriptions(raw []byte, app string) (*MessageSubscriptions, error) {
	var c MessageSubscriptions
	if !registry.ValidJSON(raw) || decode(raw, &c) != nil || c.Identities == nil || c.Services == nil {
		return nil, errors.New("invalid_message_subscriptions")
	}
	roles := map[string]bool{}
	worlds := map[int32]bool{}
	chats := 0
	gameChats := 0
	for id, s := range c.Services {
		if len(id) < 1 || len(id) > 64 || s.App != app {
			return nil, errors.New("invalid_message_service")
		}
		for _, r := range id {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
				return nil, errors.New("invalid_message_service")
			}
		}
		if s.Kind != "world-service" && (s.Role != "" || s.Erasures) {
			return nil, errors.New("unexpected_lifecycle_options")
		}
		switch s.Kind {
		case "world-service":
			if len(s.Servers) != 1 || s.Servers[0] <= 0 || !exportsign.ValidServiceRole(s.Role) || slices.Contains([]string{"game", "chat", "game-chat", "world"}, s.Role) || (!s.Exports && !s.Erasures) {
				return nil, errors.New("invalid_lifecycle_subscription")
			}
			route := lifecycleRoute(s.Role, s.Servers[0])
			if roles[route] {
				return nil, errors.New("duplicate_lifecycle_subscription")
			}
			roles[route] = true
		case "game-chat":
			gameChats++
			if gameChats > 1 || len(s.Servers) != 0 {
				return nil, errors.New("invalid_game_chat_subscription")
			}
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
	for name, sub := range c.Services {
		if sub.Kind != "world-service" {
			continue
		}
		found := false
		for _, recipient := range c.Identities {
			if recipient == name {
				found = true
			}
		}
		if !found || !worlds[sub.Servers[0]] {
			return nil, errors.New("unbound_lifecycle_subscription")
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
	Role    string `json:"role,omitempty"`
	Sending bool   `json:"sending,omitempty"`

	Job        string    `json:"job,omitempty"`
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
	outboxState
}
type messageState struct {
	Events map[string]serviceMessage `json:"events"`
}

// ServiceProgress is private request status, not a worker message. It contains
// neither credential material nor the recipient's internal service identity.
type ServiceProgress struct {
	Audience string `json:"audience"`
	ServerID int32  `json:"server_id,omitempty"`
	Status   string `json:"status"`
	Reason   string `json:"reason,omitempty"`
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
func (s *Service) enqueueErasures(ctx context.Context, tx *sql.Tx, r *Request, actor string, history []Visit, coverageUnknown bool, servers registry.State) error {
	// Without a recipient retain the request for review, never a silent success.
	var subscriptions map[string]MessageService
	if s.Messages != nil {
		subscriptions = s.Messages.Services
	}
	return s.messageTx(ctx, tx, func(q *messageState) error {
		add := func(recipient, kind, subject string, world int32, reason string) error {
			id, e := token()
			if e != nil {
				return e
			}
			m := serviceMessage{App: s.AccountsApp(), ID: id, RequestID: r.ID, Recipient: recipient, Kind: kind, Subject: subject, ServerID: world, Created: s.now(), Reason: reason, outboxState: outboxState{Status: "pending", Next: s.now()}}
			if reason != "" {
				m.Status = "blocked"
			}
			if sub := subscriptions[recipient]; sub.Kind == "world-service" {
				m.Role = sub.Role
			}
			q.Events[id] = m
			return nil
		}
		if actor != "" {
			recipient := ""
			for id, c := range subscriptions {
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
		for recipient, c := range subscriptions {
			if c.Kind == "game-chat" {
				if err := add(recipient, gameChatErasure, strconv.FormatUint(uint64(r.PVID), 10), 0, ""); err != nil {
					return err
				}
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
			for name, sub := range subscriptions {
				if sub.Kind == "world-service" && sub.Erasures && sub.Servers[0] == v.ServerID {
					if err := add(name, sub.Role+".erase.v1", strconv.FormatUint(uint64(r.PVID), 10), v.ServerID, ""); err != nil {
						return err
					}
				}
			}
			recipient := ""
			for id, c := range subscriptions {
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
			world, registered := servers.Servers[v.ServerID]
			if !registered || world.Erased || !world.SupportsDeletion {
				recipient = ""
				reason = "deletion_unsupported"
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
			if m.Role != "" {
				audience = m.Role
			}
			if m.Kind == gameChatErasure {
				audience = "game-chat"
			}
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
	if m.Role != "" || c.Kind == "world-service" {
		return c.Kind == "world-service" && c.Erasures && c.Role == m.Role && m.Kind == m.Role+".erase.v1" && len(c.Servers) == 1 && c.Servers[0] == m.ServerID
	}
	if c.Kind == "chat" {
		return m.Kind == chatErasure
	} else if c.Kind == "game-chat" {
		return m.Kind == gameChatErasure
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
