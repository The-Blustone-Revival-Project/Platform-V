// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/registry"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

var ErrNotificationConflict = errors.New("notification_lease_conflict")
var ErrNotificationExpired = errors.New("notification_expired")

type NotificationPreferences struct {
	Account   bool    `json:"account_notices"`
	Entry     bool    `json:"entry_notices"`
	Reminders bool    `json:"maintenance_reminders"`
	Servers   []int32 `json:"server_ids"`
}

// Notice contains template parameters, not credentials or arbitrary message text.
// Natara chooses presentation and must suppress mentions in server names.
type Notice struct {
	ID         string     `json:"id"`
	Recipient  string     `json:"recipient_discord_id"`
	PVID       uint32     `json:"pvid"`
	Kind       string     `json:"kind"`
	ServerID   int32      `json:"server_id,omitempty"`
	ServerName string     `json:"server_name,omitempty"`
	StartsAt   *time.Time `json:"maintenance_starts_at,omitempty"`
	ResumeAt   *time.Time `json:"resume_at,omitempty"`
	Created    time.Time  `json:"created_at"`
	Expires    time.Time  `json:"expires_at"`
	Status     string     `json:"status"`
	Attempts   int        `json:"attempts"`
	Next       time.Time  `json:"next_attempt_at"`
	Incident   string     `json:"incident"`
	Worker     string     `json:"worker,omitempty"`
	LeaseHash  string     `json:"lease_hash,omitempty"`
	LeaseUntil time.Time  `json:"lease_until,omitempty"`
}
type NoticeDelivery struct {
	Delivery   string     `json:"delivery"`
	ID         string     `json:"id"`
	Recipient  string     `json:"recipient_discord_id"`
	PVID       uint32     `json:"pvid"`
	Kind       string     `json:"kind"`
	ServerID   int32      `json:"server_id,omitempty"`
	ServerName string     `json:"server_name,omitempty"`
	StartsAt   *time.Time `json:"maintenance_starts_at,omitempty"`
	ResumeAt   *time.Time `json:"resume_at,omitempty"`
	Created    time.Time  `json:"created_at"`
	Expires    time.Time  `json:"expires_at"`
	LeaseUntil time.Time  `json:"lease_until"`
	LeaseToken string     `json:"lease_token"`
}
type noticeState struct {
	Preferences map[string]NotificationPreferences `json:"preferences"`
	Events      map[string]Notice                  `json:"events"`
	Seen        map[string]time.Time               `json:"seen"`
}

func (s *Service) notificationTTL() time.Duration {
	if s.NotificationTTL > 0 {
		return s.NotificationTTL
	}
	return 5 * time.Minute
}
func (s *Service) notificationLease() time.Duration {
	if s.NotificationLease > 0 {
		return s.NotificationLease
	}
	return 30 * time.Second
}
func (s *Service) reminderLead() time.Duration {
	if s.NotificationLead > 0 {
		return s.NotificationLead
	}
	return 2 * time.Hour
}
func (s *Service) noticeTx(ctx context.Context, tx *sql.Tx, fn func(*noticeState) error) error {
	b, e := s.Store.ReadDocument(ctx, tx, "notifications-v1")
	if e != nil {
		return e
	}
	st := noticeState{Preferences: map[string]NotificationPreferences{}, Events: map[string]Notice{}, Seen: map[string]time.Time{}}
	if len(b) > 0 {
		if e = json.Unmarshal(b, &st); e != nil {
			return e
		}
	}
	if e = fn(&st); e != nil {
		return e
	}
	b, e = json.Marshal(st)
	if e != nil {
		return e
	}
	return s.Store.WriteDocument(ctx, tx, "notifications-v1", b)
}
func (s *Service) noticeChange(ctx context.Context, fn func(*noticeState, *sql.Tx) error) error {
	return s.Store.Transaction(ctx, func(tx *sql.Tx) error { return s.noticeTx(ctx, tx, func(st *noticeState) error { return fn(st, tx) }) })
}
func (s *Service) linkedTx(ctx context.Context, tx *sql.Tx) (State, error) {
	var st State
	b, e := s.Store.ReadDocument(ctx, tx, "players-v1")
	if e != nil {
		return st, e
	}
	if len(b) > 0 {
		e = json.Unmarshal(b, &st)
	}
	return st, e
}
func noticeName(v registry.Server) string {
	if text, ok := v.Localizations["en"]; ok {
		return text.Name
	}
	for _, l := range v.Languages {
		if t, ok := v.Localizations[l]; ok {
			return t.Name
		}
	}
	return fmt.Sprintf("Server %d", v.ID)
}
func serverIncident(v registry.Server) string {
	if v.MaintenanceStartsAt != nil {
		return fmt.Sprintf("server:%d:manual:%s", v.ID, v.MaintenanceStartsAt.UTC().Format(time.RFC3339Nano))
	}
	return fmt.Sprintf("server:%d:health:%d:%d", v.ID, v.Health.Generation, v.Health.Incident)
}
func (s *Service) enqueue(st *noticeState, n Notice) error {
	now := s.now()
	key := n.Recipient + ":" + n.Kind + ":" + n.Incident
	if _, exists := st.Seen[key]; exists {
		return nil
	}
	id, e := token()
	if e != nil {
		return e
	}
	n.ID = id
	n.Created = now
	n.Expires = now.Add(s.notificationTTL())
	n.Status = "pending"
	n.Next = now
	if n.Kind == "maintenance_reminder" && n.StartsAt != nil && n.StartsAt.Before(n.Expires) {
		n.Expires = *n.StartsAt
	}
	st.Events[id] = n
	st.Seen[key] = now
	return nil
}

// Notification consent is explicit. Turning a category off also prevents
// already-queued events from being leased. Mutation shares the player receipt tx.
func (s *Service) setNotificationPreferences(ctx context.Context, tx *sql.Tx, actor string, p NotificationPreferences) error {
	if len(p.Servers) > 100 {
		return errors.New("invalid_notification_preferences")
	}
	seen := map[int32]bool{}
	for _, id := range p.Servers {
		if id <= 0 || seen[id] {
			return errors.New("invalid_notification_preferences")
		}
		seen[id] = true
	}
	if p.Servers == nil {
		p.Servers = []int32{}
	}
	return s.noticeTx(ctx, tx, func(st *noticeState) error { st.Preferences[actor] = p; return nil })
}
func (s *Service) NotificationPreferences(ctx context.Context, actor string) (NotificationPreferences, error) {
	p := NotificationPreferences{Servers: []int32{}}
	e := s.noticeChange(ctx, func(st *noticeState, _ *sql.Tx) error {
		if v, ok := st.Preferences[actor]; ok {
			p = v
		}
		return nil
	})
	return p, e
}
func (s *Service) freezeNotice(ctx context.Context, tx *sql.Tx, id uint32, resume *time.Time) error {
	players, e := s.linkedTx(ctx, tx)
	if e != nil {
		return e
	}
	var epoch int64
	if e = tx.QueryRowContext(ctx, "SELECT credential_epoch FROM accounts WHERE pvid=?", id).Scan(&epoch); e != nil {
		return e
	}
	return s.noticeTx(ctx, tx, func(st *noticeState) error {
		for actor, v := range players.Links {
			if v.PVID == id && st.Preferences[actor].Account {
				return s.enqueue(st, Notice{Recipient: actor, PVID: id, Kind: "account_suspended", ResumeAt: resume, Incident: fmt.Sprintf("freeze:%d:%d", id, epoch)})
			}
		}
		return nil
	})
}

// Entry notices require a valid account credential even when the world is
// unavailable. An attacker knowing only a PVID cannot cause a victim DM.
func (s *Service) NotifyEntryDenied(ctx context.Context, id int32, pvid uint32, vs string) error {
	if _, e := s.Accounts.VerifyCredential(ctx, s.AccountsApp(), pvid, vs); e != nil {
		if errors.Is(e, accounts.ErrCredentials) || errors.Is(e, accounts.ErrNotFound) {
			return nil
		}
		return e
	}
	worlds, e := s.Servers(ctx)
	if e != nil {
		return e
	}
	v, ok := worlds.Servers[id]
	if !ok || v.Disabled || v.ClientState(s.now()) != 5 {
		return nil
	}
	return s.noticeChange(ctx, func(st *noticeState, tx *sql.Tx) error {
		players, e := s.linkedTx(ctx, tx)
		if e != nil {
			return e
		}
		for actor, who := range players.Links {
			if who.PVID == pvid && st.Preferences[actor].Entry {
				return s.enqueue(st, Notice{Recipient: actor, PVID: pvid, Kind: "maintenance_entry_denied", ServerID: id, ServerName: noticeName(v), StartsAt: v.MaintenanceStartsAt, Incident: serverIncident(v)})
			}
		}
		return nil
	})
}
func (s *Service) notificationSweep(st *noticeState) {
	now := s.now()
	for id, n := range st.Events {
		if (n.Status == "pending" || n.Status == "leased") && !now.Before(n.Expires) {
			n.Status = "expired"
			st.Events[id] = n
		}
		if now.Sub(n.Expires) > 24*time.Hour {
			delete(st.Events, id)
		}
	}
	// Retain incident deduplication longer than delivery data. Retried requests
	// after the five-minute deadline must not regenerate the same incident.
	for k, at := range st.Seen {
		if now.Sub(at) > 30*24*time.Hour {
			delete(st.Seen, k)
		}
	}
}
func (s *Service) NotificationsTick(ctx context.Context) error {
	worlds, e := s.Servers(ctx)
	if e != nil {
		return e
	}
	now := s.now()
	return s.noticeChange(ctx, func(st *noticeState, tx *sql.Tx) error {
		s.notificationSweep(st)
		players, e := s.linkedTx(ctx, tx)
		if e != nil {
			return e
		}
		for actor, p := range st.Preferences {
			who, ok := players.Links[actor]
			if !ok || !p.Reminders {
				continue
			}
			ids := p.Servers
			if len(ids) == 0 {
				history, e := visits(ctx, tx, who.PVID)
				if e != nil {
					return e
				}
				var last Visit
				for _, v := range history {
					if v.LastAt.After(last.LastAt) {
						last = v
					}
				}
				if last.ServerID > 0 {
					ids = []int32{last.ServerID}
				}
			}
			for _, id := range ids {
				v, ok := worlds.Servers[id]
				if !ok || v.Disabled || v.MaintenanceStartsAt == nil {
					continue
				}
				due := v.MaintenanceStartsAt.Add(-s.reminderLead())
				if now.Before(due) || !now.Before(due.Add(s.notificationTTL())) || !now.Before(*v.MaintenanceStartsAt) {
					continue
				}
				if e = s.enqueue(st, Notice{Recipient: actor, PVID: who.PVID, Kind: "maintenance_reminder", ServerID: id, ServerName: noticeName(v), StartsAt: v.MaintenanceStartsAt, Incident: serverIncident(v)}); e != nil {
					return e
				}
			}
		}
		return nil
	})
}
func noticeAllowed(st *noticeState, n Notice) bool {
	p := st.Preferences[n.Recipient]
	switch n.Kind {
	case "account_suspended":
		return p.Account
	case "maintenance_entry_denied":
		return p.Entry
	case "maintenance_reminder":
		return p.Reminders
	}
	return false
}

// Recheck cancellation and administrative changes before claiming a notice.
func (s *Service) noticeCurrent(ctx context.Context, tx *sql.Tx, n Notice, worlds registry.State) bool {
	if n.Kind == "account_suspended" {
		var frozen bool
		var resume sql.NullInt64
		return tx.QueryRowContext(ctx, "SELECT frozen,resume_at FROM accounts WHERE pvid=?", n.PVID).Scan(&frozen, &resume) == nil && frozen && (!resume.Valid || s.now().Before(time.Unix(resume.Int64, 0)))
	}
	v, ok := worlds.Servers[n.ServerID]
	if !ok || v.Disabled || serverIncident(v) != n.Incident {
		return false
	}
	if n.Kind == "maintenance_reminder" {
		return v.MaintenanceStartsAt != nil && s.now().Before(*v.MaintenanceStartsAt)
	}
	return v.ClientState(s.now()) == 5
}

// ClaimNotices leases atomically across consumers. Expiry takes precedence over
// leases, and lease tokens are returned once but only their hashes are persisted.
func (s *Service) ClaimNotices(ctx context.Context, worker string, limit int) ([]NoticeDelivery, error) {
	out := []NoticeDelivery{}
	worlds, e := s.Servers(ctx)
	if e != nil {
		return nil, e
	}
	e = s.noticeChange(ctx, func(st *noticeState, tx *sql.Tx) error {
		s.notificationSweep(st)
		ids := []string{}
		for id := range st.Events {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool {
			a, b := st.Events[ids[i]], st.Events[ids[j]]
			if (a.Kind == "maintenance_reminder") != (b.Kind == "maintenance_reminder") {
				return b.Kind == "maintenance_reminder"
			}
			if a.Created.Equal(b.Created) {
				return a.ID < b.ID
			}
			return a.Created.Before(b.Created)
		})
		for _, id := range ids {
			n := st.Events[id]
			if n.Status != "pending" && n.Status != "leased" {
				continue
			}
			if !noticeAllowed(st, n) || !s.noticeCurrent(ctx, tx, n, worlds) {
				n.Status = "cancelled"
				st.Events[id] = n
				continue
			}
			if s.now().Before(n.Next) || (n.Status == "leased" && s.now().Before(n.LeaseUntil)) {
				continue
			}
			lease, e := token()
			if e != nil {
				return e
			}
			n.Status = "leased"
			n.Worker = worker
			n.LeaseHash = digest(lease)
			n.Attempts++
			n.LeaseUntil = s.now().Add(s.notificationLease())
			if n.Expires.Before(n.LeaseUntil) {
				n.LeaseUntil = n.Expires
			}
			st.Events[id] = n
			out = append(out, NoticeDelivery{Delivery: "dm", ID: n.ID, Recipient: n.Recipient, PVID: n.PVID, Kind: n.Kind, ServerID: n.ServerID, ServerName: n.ServerName, StartsAt: n.StartsAt, ResumeAt: n.ResumeAt, Created: n.Created, Expires: n.Expires, LeaseUntil: n.LeaseUntil, LeaseToken: lease})
			if len(out) >= limit {
				break
			}
		}
		return nil
	})
	return out, e
}

// AckNotice is idempotent for the same terminal outcome. A send accepted by
// Discord immediately before a crash may still be duplicated after lease expiry.
func (s *Service) AckNotice(ctx context.Context, worker, id, lease, outcome string, retry time.Duration) error {
	var result error
	e := s.noticeChange(ctx, func(st *noticeState, _ *sql.Tx) error {
		s.notificationSweep(st)
		n, ok := st.Events[id]
		if !ok {
			return sql.ErrNoRows
		}
		if n.Worker != worker || n.LeaseHash != digest(lease) {
			return ErrNotificationConflict
		}
		if n.Status == "expired" {
			result = ErrNotificationExpired
			return nil
		}
		if n.Status == "delivered" || n.Status == "undeliverable" {
			if n.Status == outcome {
				return nil
			}
			return ErrNotificationConflict
		}
		if n.Status != "leased" || !s.now().Before(n.LeaseUntil) {
			return ErrNotificationConflict
		}
		switch outcome {
		case "delivered", "undeliverable":
			n.Status = outcome
		case "retry":
			n.Status = "pending"
			delay := time.Duration(1<<min(n.Attempts, 6)) * time.Second
			if retry > delay {
				delay = retry
			}
			n.Next = s.now().Add(delay)
			n.Worker = ""
			n.LeaseHash = ""
			n.LeaseUntil = time.Time{}
		default:
			return errors.New("invalid_notification_outcome")
		}
		st.Events[id] = n
		return nil
	})
	if e != nil {
		return e
	}
	return result
}
func (s *Service) eraseNotices(ctx context.Context, tx *sql.Tx, actor string) error {
	return s.noticeTx(ctx, tx, func(st *noticeState) error {
		delete(st.Preferences, actor)
		for id, n := range st.Events {
			if n.Recipient == actor {
				delete(st.Events, id)
			}
		}
		for k := range st.Seen {
			if strings.HasPrefix(k, actor+":") {
				delete(st.Seen, k)
			}
		}
		return nil
	})
}
