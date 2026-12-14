// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"
)

// NotificationHandler is worker-only. A Discord actor header is neither needed
// nor accepted as authority; the verified certificate needs notifications scope.
type NotificationHandler struct {
	Service    *Service
	Identities registry.Identities
	Log        *slog.Logger
}

func (h NotificationHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	tracked := &statusWriter{ResponseWriter: w, status: 200}
	w = tracked
	defer func() {
		if h.Log != nil {
			h.Log.Info("notification_request", "status", tracked.status, "duration_ms", time.Since(start).Milliseconds())
		}
	}()
	if !h.Identities.Allows(r.TLS, "notifications") {
		send(w, 403, map[string]string{"error": "notifications_scope_required"})
		return
	}
	worker := ""
	for _, uri := range r.TLS.PeerCertificates[0].URIs {
		for _, scope := range h.Identities[uri.String()] {
			if scope == "notifications" {
				worker = uri.String()
			}
		}
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || media != "application/json" {
		send(w, 415, map[string]string{"error": "use_json"})
		return
	}
	if r.URL.RawQuery != "" {
		send(w, 400, map[string]string{"error": "invalid_query"})
		return
	}
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if e != nil {
		send(w, 413, map[string]string{"error": "too_large"})
		return
	}
	if !registry.ValidJSON(body) {
		send(w, 400, map[string]string{"error": "invalid_json"})
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/internal/natara/v1/notifications/")
	if path == "claim" {
		var v struct {
			Limit int `json:"limit"`
		}
		if decode(body, &v) != nil || v.Limit < 0 || v.Limit > 100 {
			send(w, 400, map[string]string{"error": "invalid_claim"})
			return
		}
		if v.Limit == 0 {
			v.Limit = 20
		}
		notices, e := h.Service.ClaimNotices(r.Context(), worker, v.Limit)
		if e != nil {
			send(w, 503, map[string]string{"error": "notification_unavailable"})
			return
		}
		if h.Log != nil {
			h.Log.Info("notification_claim", "count", len(notices))
		}
		send(w, 200, map[string]any{"data": notices})
		return
	}
	if path == "ack" {
		var v struct {
			ID      string `json:"id"`
			Lease   string `json:"lease_token"`
			Outcome string `json:"outcome"`
			Retry   int    `json:"retry_after_seconds"`
		}
		if decode(body, &v) != nil || len(v.ID) != 43 || len(v.Lease) != 43 || v.Retry < 0 || v.Retry > 86400 || (v.Outcome != "delivered" && v.Outcome != "undeliverable" && v.Outcome != "retry") {
			send(w, 400, map[string]string{"error": "invalid_ack"})
			return
		}
		e = h.Service.AckNotice(r.Context(), worker, v.ID, v.Lease, v.Outcome, time.Duration(v.Retry)*time.Second)
		switch {
		case errors.Is(e, ErrNotificationExpired):
			send(w, 410, map[string]string{"error": "notification_expired"})
		case errors.Is(e, ErrNotificationConflict):
			send(w, 409, map[string]string{"error": "lease_conflict"})
		case errors.Is(e, sql.ErrNoRows):
			send(w, 404, map[string]string{"error": "not_found"})
		case e != nil:
			send(w, 503, map[string]string{"error": "notification_unavailable"})
		default:
			if h.Log != nil {
				h.Log.Info("notification_ack", "outcome", v.Outcome)
			}
			send(w, 200, map[string]bool{"acknowledged": true})
		}
		return
	}
	http.NotFound(w, r)
}
