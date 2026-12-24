// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"

	"io"
	"log/slog"
	"mime"
	"net/http"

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
	blocked := r.URL.Path == "/internal/natara/v1/notifications/dm-unavailable"
	if !blocked && r.URL.Path != "/internal/natara/v1/notifications/authorize" {
		http.NotFound(w, r)
		return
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
	var req struct {
		ID string `json:"id"`
	}
	if decode(body, &req) != nil || len(req.ID) != 43 {
		send(w, 400, map[string]string{"error": "invalid_request"})
		return
	}
	handler := h.Service.authorizeNotice
	if blocked {
		handler = h.Service.dmUnavailable
	}
	result, err := handler(r.Context(), req.ID)
	if err != nil {
		send(w, 503, map[string]string{"error": "notification_unavailable"})
		return
	}
	send(w, 200, result)
}
