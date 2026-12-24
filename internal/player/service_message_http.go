// SPDX-License-Identifier: GPL-3.0-only
package player

import (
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
	if r.URL.Path != "/internal/services/v1/messages/export" {
		http.NotFound(w, r)
		return
	}
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || media != "application/json" {
		w.WriteHeader(415)
		return
	}
	h.contribute(w, r, recipient)
}
