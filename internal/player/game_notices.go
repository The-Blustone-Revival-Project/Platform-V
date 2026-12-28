// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/pushoptions"
	"blustone-platformv/internal/registry"
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"time"
)

var eventKey = regexp.MustCompile("^[A-Za-z0-9_-]{1,96}$")

func gameKind(kind string) bool {
	return kind != "do_not_disturb" && slices.Contains(pushoptions.IDs(), kind)
}

// All sources use the same transaction for the consent decision and queue write.
// Account suspension is independently opt-in and exempt only from world mute.
func (s *Service) preferenceAllows(ctx context.Context, tx *sql.Tx, st *noticeState, n Notice) (bool, error) {
	// Support is an independent operator assignment, never a player permission.
	if n.Kind == supportKind {
		return s.PVSupportRecipients[n.Recipient], nil
	}
	players, err := s.linkedTx(ctx, tx)
	if err != nil {
		return false, err
	}
	who, ok := players.Links[n.Recipient]
	if !ok || who.PVID != n.PVID {
		return false, nil
	}
	prefs, err := pushoptions.Load(ctx, s.Store, tx, n.PVID)
	if err != nil || prefs.Global {
		return false, err
	}
	if n.Kind == "account_suspended" || n.Kind == "account_deletion_scheduled" {
		return noticeAllowed(st, n), nil
	}
	rows := prefs.ForWorld(n.ServerID)
	enabled := false
	for _, row := range rows {
		if row.ID == "do_not_disturb" && row.Active == 1 {
			return false, nil
		}
		if row.ID == n.Kind {
			enabled = row.Active == 1
		}
	}
	if gameKind(n.Kind) {
		if !enabled {
			return false, nil
		}
		var visited bool
		err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM account_visits WHERE pvid=? AND server_id=?)", n.PVID, n.ServerID).Scan(&visited)
		return visited, err
	}
	if n.Kind == "maintenance_reminder" {
		ids := st.Preferences[n.Recipient].Servers
		if len(ids) > 0 {
			return noticeAllowed(st, n) && slices.Contains(ids, n.ServerID), nil
		}
		history, e := visits(ctx, tx, n.PVID)
		if e != nil {
			return false, e
		}
		var last Visit
		for _, v := range history {
			if v.LastAt.After(last.LastAt) {
				last = v
			}
		}
		if last.ServerID != n.ServerID {
			return false, nil
		}
	}
	return noticeAllowed(st, n), nil
}

type gameEvent struct {
	PVID  uint32 `json:"pvid"`
	Kind  string `json:"kind"`
	Event string `json:"event_id"`
	TTL   int    `json:"ttl_seconds,omitempty"`
}

// Validator.ServeHTTP has already verified exactly one current world binding.
// Never take a world ID, Discord identity or message text from a game server.
func (h Validator) gameNotice(w http.ResponseWriter, r *http.Request, body []byte) {
	var req gameEvent
	if !registry.ValidJSON(body) || decode(body, &req) != nil || req.PVID == 0 || !gameKind(req.Kind) || !eventKey.MatchString(req.Event) || req.TTL < 0 || req.TTL > 86400 {
		send(w, 400, map[string]string{"error": "invalid_request"})
		return
	}
	for _, uri := range r.TLS.PeerCertificates[0].URIs {
		if binding, ok := h.Bindings[uri.String()]; ok && len(h.Identities[uri.String()]) != 0 {
			if err := h.Service.enqueueGame(r.Context(), binding, req); err != nil {
				send(w, 503, map[string]string{"error": "notification_unavailable"})
				return
			}
			// Avoid revealing account linkage, visit history or preference state.
			send(w, 202, map[string]bool{"accepted": true})
			return
		}
	}
	w.WriteHeader(403)
}

func (s *Service) enqueueGame(ctx context.Context, b ValidatorBinding, req gameEvent) error {
	return s.noticeChange(ctx, func(st *noticeState, tx *sql.Tx) error {
		players, err := s.linkedTx(ctx, tx)
		if err != nil {
			return err
		}
		for actor, who := range players.Links {
			if who.PVID != req.PVID {
				continue
			}
			n := Notice{Recipient: actor, PVID: req.PVID, Kind: req.Kind, ServerID: b.ServerID, WorldOwner: b.Owner, ServerName: fmt.Sprintf("World #%d", b.ServerID), Incident: fmt.Sprintf("game:%d:%s", b.ServerID, req.Event)}
			if req.TTL > 0 {
				n.Expires = s.now().Add(time.Duration(req.TTL) * time.Second)
			}
			return s.enqueue(ctx, tx, st, n)
		}
		return nil
	})
}

// Authorize a broker delivery against the original PV record, including its
// exact recipient, current incident and deadline. Never infer consent from a job.
func (s *Service) authorizeNotice(ctx context.Context, id string) (map[string]any, error) {
	result := map[string]any{"allowed": false}
	worlds, err := s.Servers(ctx)
	if err != nil {
		return nil, err
	}
	var game *Notice
	err = s.noticeChange(ctx, func(st *noticeState, tx *sql.Tx) error {
		n, ok := st.Events[id]
		if !ok || (n.Status != "published" && n.Status != "publishing") || !s.now().Before(n.Expires) {
			return nil
		}
		allowed, e := s.preferenceAllows(ctx, tx, st, n)
		if e != nil || !allowed || !s.noticeCurrent(ctx, tx, n, worlds) {
			return e
		}
		if gameKind(n.Kind) {
			game = &n
		}
		result = map[string]any{"allowed": true, "payload": brokerPayload(n), "created_at": n.Created, "expires_at": n.Expires}
		return nil
	})
	if err == nil && game != nil {
		if e := s.Registry.AuthorizeValidator(ctx, game.ServerID, game.WorldOwner); e != nil {
			if fault, ok := e.(*registry.Fault); ok && fault.Status == 403 {
				return map[string]any{"allowed": false}, nil
			}
			return nil, e
		}
	}
	return result, err
}
