// SPDX-License-Identifier: GPL-3.0-only
// Package observability emits operational metadata, never request/response content.
package observability

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

type contextKey struct{}
type result struct {
	code            *int
	outcome         string
	operation       string
	created, linked bool
}

// AccountCreated marks a committed guest or Discord signup once per request.
func AccountCreated(ctx context.Context) {
	if v, ok := ctx.Value(contextKey{}).(*result); ok {
		v.created = true
	}
}

// DiscordLinked counts the first association, including a Discord-first signup.
func DiscordLinked(ctx context.Context) {
	if v, ok := ctx.Value(contextKey{}).(*result); ok {
		v.linked = true
	}
}

// Operation labels a validated workflow, without account or request identifiers.
func Operation(ctx context.Context, value string) {
	switch value {
	case "discord_login", "discord_link", "pv_export", "account_deletion":
		if v, ok := ctx.Value(contextKey{}).(*result); ok {
			v.operation = value
		}
	}
}

// Result records a logical native result without inspecting its JSON payload.
func Result(ctx context.Context, code int) {
	if v, ok := ctx.Value(contextKey{}).(*result); ok {
		v.code = &code
	}
}

// Outcome is restricted to fixed categories, including redirect-based OAuth failures.
func Outcome(ctx context.Context, value string) {
	switch value {
	case "success", "failure", "cancelled":
		if v, ok := ctx.Value(contextKey{}).(*result); ok {
			v.outcome = value
		}
	}
}

// Tracker counters cover completed HTTP requests on all PV listeners. They reset
// at process restart; Loki supplies history rather than querying the account DB.
type Tracker struct {
	Log                        *slog.Logger
	started                    time.Time
	requests, failures, active atomic.Int64
}

func New(log *slog.Logger) *Tracker { return &Tracker{Log: log, started: time.Now()} }
func (t *Tracker) Summary() {
	// Zero event deltas keep quiet intervals distinct from gaps in collection.
	// Positive deltas are emitted once, on the request that committed them.
	t.Log.Info("service_summary",
		"uptime_seconds", int64(time.Since(t.started).Seconds()),
		"requests", t.requests.Load(), "errors", t.failures.Load(), "active_requests", t.active.Load(),
		"account_created", 0, "discord_linked", 0)
}
func (t *Tracker) Run(ctx context.Context, interval time.Duration) {
	if interval == 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t.Summary()
		}
	}
}

type response struct {
	http.ResponseWriter
	status, bytes int
}

func (w *response) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.ResponseWriter.WriteHeader(status)
	}
}
func (w *response) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	n, e := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, e
}
func (w *response) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (t *Tracker) Wrap(surface string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		t.active.Add(1)
		state := &result{}
		tracked := &response{ResponseWriter: w}
		defer func() {
			recovered := recover()
			status := tracked.status
			if status == 0 {
				status = 200
			}
			if recovered != nil {
				status = 500
			}
			outcome := state.outcome
			if recovered != nil || status >= 400 {
				outcome = "failure"
			}
			if outcome == "" {
				outcome = "success"
				if status >= 400 || (state.code != nil && *state.code != 1) {
					outcome = "failure"
				}
			}
			t.active.Add(-1)
			t.requests.Add(1)
			if outcome == "failure" {
				t.failures.Add(1)
			}
			method := r.Method
			switch method {
			case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
			default:
				method = "OTHER"
			}
			attrs := []any{"surface", surface, "route", Route(r.URL.Path), "method", method, "status", status, "duration_ms", float64(time.Since(started).Microseconds()) / 1000, "response_bytes", tracked.bytes, "outcome", outcome}
			if state.created {
				attrs = append(attrs, "account_created", 1)
			}
			if state.linked {
				attrs = append(attrs, "discord_linked", 1)
			}
			if state.operation != "" {
				attrs = append(attrs, "operation", state.operation)
			}
			if tracked.Header().Get("Idempotency-Replayed") == "true" {
				attrs = append(attrs, "replayed", true)
			}
			if state.code != nil {
				attrs = append(attrs, "result_code", *state.code)
			}
			t.Log.Info("http_request", attrs...)
			if recovered != nil {
				panic(recovered)
			}
		}()
		next.ServeHTTP(tracked, r.WithContext(context.WithValue(r.Context(), contextKey{}, state)))
	})
}

// Literal templates prevent account IDs, photo names and unknown URLs becoming
// log content or unbounded labels. Query strings never enter this function.
var routes = strings.Fields(`
/healthz /readyz /v2/account/RegisterGuest /v2/account/Login /account/Unregister /account/ConfirmNickname
/message/GetReceivedList /message/GetSentList /message/GetUnreadCount /message/Send /message/Read /message/Archive /message/RemoveReceived /message/RemoveSent /message/TakeAttachment
/push/GetOption /push/SetOption /pv_account/get_token /launcher/GetBaseInfo /web/login /web/account /web/return
/oauth/discord/start /oauth/discord/callback /web-api/cancel-deletion /web-api/me /web-api/country /web-api/complete
/web-api/link /web-api/delete /web-api/export /web-api/export/redeem
/web-api/logout /web-api/support /profiles/{photo} /exports/signing-key /support
/internal/accounts/v1/mail /internal/platform/v1/mail /internal/accounts/v1/resolve-player-context /internal/accounts/v1/daily-veteran /internal/accounts/v1/notifications /internal/natara/v1/notifications/authorize /internal/natara/v1/notifications/dm-unavailable
/internal/natara/v1/resources /internal/natara/v1/me /internal/natara/v1/principals /internal/natara/v1/principals/{discord_id}
/internal/natara/v1/policies/terms /internal/natara/v1/policies/privacy
/internal/natara/v1/servers /internal/natara/v1/servers/{id}
/internal/natara/v1/servers/{id}/disabled /internal/natara/v1/servers/{id}/owner
/internal/natara/v1/servers/{id}/maintenance /internal/natara/v1/servers/{id}/crowded
/internal/natara/v1/servers/{id}/new /internal/natara/v1/settings /internal/natara/v1/catalog
/internal/natara/v1/players/me
/internal/natara/v1/players/me/nickname /internal/natara/v1/players/me/nickname/availability
/internal/natara/v1/players/me/cancel-deletion /internal/natara/v1/players/me/revoke /internal/natara/v1/players/me/requests
/internal/natara/v1/players/me/requests/{request_id}
/internal/natara/v1/players/me/requests/{request_id}/export
/internal/natara/v1/players/me/photo /internal/natara/v1/players/{pvid}/freeze
/internal/natara/v1/players/me/time-zone
/internal/natara/v1/players/me/preferred-world /internal/natara/v1/players/me/game-notifications /internal/natara/v1/players/me/notifications
/internal/services/v1/messages/export
/internal/natara/v1/service-messages/list /internal/natara/v1/service-messages/resolve
`)

func Route(path string) string {
	for _, route := range routes {
		if route == path {
			return route
		}
	}
	parts := strings.Split(path, "/")
	for _, route := range routes {
		pattern := strings.Split(route, "/")
		if len(pattern) != len(parts) {
			continue
		}
		match := true
		for i, p := range pattern {
			if strings.HasPrefix(p, "{") {
				if parts[i] == "" {
					match = false
				}
				continue
			}
			if p != parts[i] {
				match = false
				break
			}
		}
		if match {
			return route
		}
	}
	return "unmatched"
}
