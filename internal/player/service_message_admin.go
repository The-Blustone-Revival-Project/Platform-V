// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"
	"database/sql"
	"errors"
	"io"
	"mime"
	"net/http"
	"sort"
	"time"
)

// Administrative review is separate from worker access. No raw subject payload
// is returned. Only a configured management identity acting for a PV owner can
// resume or explicitly cancel unresolved delivery; workers cannot self-cancel.
type ServiceMessageAdminHandler struct {
	Service    *Service
	Identities registry.Identities
}

func (h ServiceMessageAdminHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.Identities.Allows(r.TLS, "manage") {
		send(w, 403, map[string]string{"error": "forbidden"})
		return
	}
	actor := r.Header.Get("X-Discord-User-ID")
	if len(r.Header.Values("X-Discord-User-ID")) != 1 || !registry.ValidDiscordID(actor) {
		send(w, 400, map[string]string{"error": "invalid_actor"})
		return
	}
	st, e := h.Service.Registry.Repo.Read(r.Context())
	if e != nil {
		send(w, 503, map[string]string{"error": "service_unavailable"})
		return
	}
	if st.Roles[actor] != registry.PVOwner {
		send(w, 403, map[string]string{"error": "forbidden"})
		return
	}
	available, e := h.Service.OwnerAvailable(r.Context(), actor)
	if e != nil {
		send(w, 503, map[string]string{"error": "service_unavailable"})
		return
	}
	if !available {
		send(w, 409, map[string]string{"error": "account_deletion_pending"})
		return
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	if r.URL.RawQuery != "" {
		send(w, 400, map[string]string{"error": "invalid_query"})
		return
	}
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || media != "application/json" {
		send(w, 415, map[string]string{"error": "use_json"})
		return
	}
	b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if e != nil {
		send(w, 413, map[string]string{"error": "too_large"})
		return
	}
	if !registry.ValidJSON(b) {
		send(w, 400, map[string]string{"error": "invalid_json"})
		return
	}
	switch r.URL.Path {
	case "/internal/natara/v1/service-messages/list":
		var v struct {
			Limit int    `json:"limit"`
			After string `json:"after"`
		}
		if decode(b, &v) != nil || v.Limit < 0 || v.Limit > 100 || (v.After != "" && len(v.After) != 43) {
			send(w, 400, map[string]string{"error": "invalid_list"})
			return
		}
		if v.Limit == 0 {
			v.Limit = 20
		}
		out := []map[string]any{}
		next := ""
		e = h.Service.Store.Transaction(r.Context(), func(tx *sql.Tx) error {
			return h.Service.messageTx(r.Context(), tx, func(q *messageState) error {
				ids := []string{}
				for id := range q.Events {
					if id > v.After {
						ids = append(ids, id)
					}
				}
				sort.Strings(ids)
				for i, id := range ids {
					if i >= v.Limit {
						next = ids[i-1]
						break
					}
					m := q.Events[id]
					out = append(out, map[string]any{"id": m.ID, "type": m.Kind, "server_id": m.ServerID, "status": m.Status, "reason": m.Reason, "created_at": m.Created, "attempts": m.Attempts})
				}
				return nil
			})
		})
		if e != nil {
			send(w, 503, map[string]string{"error": "message_queue_unavailable"})
			return
		}
		send(w, 200, map[string]any{"data": out, "next": next})
	case "/internal/natara/v1/service-messages/resolve":
		var v struct {
			ID     string `json:"id"`
			Action string `json:"action"`
			Reason string `json:"reason"`
		}
		if decode(b, &v) != nil || len(v.ID) != 43 || !((v.Action == "resume" && v.Reason == "") || (v.Action == "cancel" && (v.Reason == "recipient_retired" || v.Reason == "request_withdrawn" || v.Reason == "manual_resolution"))) {
			send(w, 400, map[string]string{"error": "invalid_resolution"})
			return
		}
		e = h.Service.serviceMessageChange(r.Context(), func(q *messageState) error {
			m, ok := q.Events[v.ID]
			if !ok {
				return sql.ErrNoRows
			}
			if m.Status == "cancelled" && v.Action == "cancel" && m.Reason == v.Reason {
				return nil
			}
			if m.Sending || m.Status == "completed" || m.Status == "cancelled" || (m.Status == "leased" && h.Service.now().Before(m.LeaseUntil)) {
				return errOutboxConflict
			}
			if v.Action == "cancel" {
				m.Status = "cancelled"
				m.Completed = h.Service.now()
				m.Reason = v.Reason
			} else {
				recipient := ""
				if h.Service.Messages != nil {
					for id, c := range h.Service.Messages.Services {
						if m.Role != "" && h.Service.messageAuthorized(id, m) {
							recipient = id
						}
						if m.App == c.App && ((m.Kind == chatErasure && c.Kind == "chat") || (m.Kind == gameChatErasure && c.Kind == "game-chat")) {
							recipient = id
						}
						if m.App == c.App && m.Kind == gameErasure && m.Subject != "" && c.Kind == "game" && st.Servers[m.ServerID].SupportsDeletion && !st.Servers[m.ServerID].Erased {
							for _, world := range c.Servers {
								if world == m.ServerID {
									recipient = id
								}
							}
						}
					}
				}
				if recipient == "" {
					return errOutboxConflict
				}
				m.Recipient = recipient
				m.Status = "pending"
				m.Reason = ""
				m.Next = h.Service.now()
			}
			m.ReviewedBy = actor
			m.ReviewedAt = h.Service.now()

			m.LeaseUntil = time.Time{}
			q.Events[m.ID] = m
			return nil
		})
		switch {
		case errors.Is(e, sql.ErrNoRows):
			send(w, 404, map[string]string{"error": "not_found"})
		case errors.Is(e, errOutboxConflict):
			send(w, 409, map[string]string{"error": "resolution_conflict"})
		case e != nil:
			send(w, 503, map[string]string{"error": "message_queue_unavailable"})
		default:
			send(w, 200, map[string]bool{"updated": true})
		}
	default:
		http.NotFound(w, r)
	}
}
