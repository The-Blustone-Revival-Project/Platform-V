// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/messagequeue"
	"blustone-platformv/internal/registry"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"time"
)

// ServiceMessageHandler is mounted only on the private mTLS listener. Its
// subscription file is independent of both validation and notifications scopes.
type ServiceMessageHandler struct {
	Service *Service
	Log     *slog.Logger
}

func (h ServiceMessageHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	tracked := &statusWriter{ResponseWriter: w, status: 200}
	w = tracked
	start := time.Now()
	defer func() {
		if h.Log != nil {
			h.Log.Info("service_message_request", "status", tracked.status, "duration_ms", time.Since(start).Milliseconds())
		}
	}()
	recipient, ok := h.Service.Messages.Recipient(r.TLS)
	if !ok {
		send(w, 403, map[string]string{"error": "message_subscription_required"})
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
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if e != nil {
		send(w, 413, map[string]string{"error": "too_large"})
		return
	}
	if !registry.ValidJSON(body) {
		send(w, 400, map[string]string{"error": "invalid_json"})
		return
	}
	switch r.URL.Path {
	case "/internal/services/v1/messages/claim":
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
		messages, e := h.Service.ClaimServiceMessages(r.Context(), recipient, v.Limit)
		if e != nil {
			send(w, 503, map[string]string{"error": "message_queue_unavailable"})
			return
		}
		if h.Log != nil {
			h.Log.Info("service_message_claim", "count", len(messages))
		}
		send(w, 200, map[string]any{"data": messages})
	case "/internal/services/v1/messages/ack", "/internal/services/v1/messages/renew":
		var v struct {
			ID      string `json:"id"`
			Lease   string `json:"lease_token"`
			Outcome string `json:"outcome"`
			Retry   int    `json:"retry_after_seconds"`
			Reason  string `json:"reason"`
		}
		renew := r.URL.Path == "/internal/services/v1/messages/renew"
		valid := decode(body, &v) == nil && len(v.ID) == 43 && len(v.Lease) == 43 && v.Retry >= 0 && v.Retry <= 86400
		if renew {
			valid = valid && v.Outcome == "" && v.Reason == "" && v.Retry == 0
			v.Outcome = "renew"
		} else {
			valid = valid && (v.Outcome == "completed" || v.Outcome == "retry" || v.Outcome == "blocked")
			valid = valid && ((v.Outcome == "blocked" && (v.Reason == "manual_review_required" || v.Reason == "retained_evidence" || v.Reason == "unsupported_scope")) || (v.Outcome != "blocked" && v.Reason == ""))
			valid = valid && (v.Outcome == "retry" || v.Retry == 0)
		}
		if !valid {
			send(w, 400, map[string]string{"error": "invalid_ack"})
			return
		}
		until, e := h.Service.AckServiceMessage(r.Context(), recipient, v.ID, v.Lease, v.Outcome, v.Reason, time.Duration(v.Retry)*time.Second)
		switch {
		case errors.Is(e, sql.ErrNoRows):
			send(w, 404, map[string]string{"error": "not_found"})
		case errors.Is(e, messagequeue.ErrConflict):
			send(w, 409, map[string]string{"error": "lease_conflict"})
		case e != nil:
			send(w, 503, map[string]string{"error": "message_queue_unavailable"})
		default:
			if h.Log != nil {
				h.Log.Info("service_message_ack", "outcome", v.Outcome)
			}
			if renew {
				send(w, 200, map[string]any{"lease_until": until})
			} else {
				send(w, 200, map[string]bool{"acknowledged": true})
			}
		}
	default:
		http.NotFound(w, r)
	}
}
