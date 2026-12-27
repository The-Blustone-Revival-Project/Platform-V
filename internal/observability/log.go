// SPDX-License-Identifier: GPL-3.0-only
package observability

import (
	"errors"
	"io"
	stdlog "log"
	"log/slog"
	"strings"
	"time"
)

type serverErrors struct{ log *slog.Logger }

func (w serverErrors) Write(p []byte) (int, error) {
	// net/http's default messages include remote IPs and can include panic
	// values. Keep the operational signal without forwarding that raw text.
	w.log.Warn("http_server_error")
	return len(p), nil
}
func ServerErrors(log *slog.Logger) *stdlog.Logger { return stdlog.New(serverErrors{log}, "", 0) }

// Logger uses an attribute allowlist as a second guard against accidentally
// logging credentials. Call sites must still use fixed event names and safe
// values: a field allowlist cannot sanitize secrets placed in an allowed field.
func Logger(out io.Writer, level string) (*slog.Logger, error) {
	var parsed slog.Level
	switch strings.ToLower(level) {
	case "debug":
		parsed = slog.LevelDebug
	case "", "info":
		parsed = slog.LevelInfo
	case "warn":
		parsed = slog.LevelWarn
	case "error":
		parsed = slog.LevelError
	default:
		return nil, errors.New("invalid log level")
	}
	allowed := map[string]bool{}
	for _, key := range strings.Fields("time level msg service surface route method status result_code res_ver duration_ms response_bytes operation outcome account_created discord_linked count uptime_seconds requests errors active_requests server_id ready action revision replayed code listen mtls request_id") {
		allowed[key] = true
	}
	handler := slog.NewJSONHandler(out, &slog.HandlerOptions{Level: parsed, ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		_, builtinLevel := a.Value.Any().(slog.Level)
		if len(groups) > 0 || !allowed[a.Key] || (a.Value.Kind() == slog.KindAny && !(a.Key == "level" && builtinLevel)) || a.Value.Kind() == slog.KindGroup {
			return slog.Attr{}
		}
		if a.Key == "route" {
			a = slog.String("route", Route(a.Value.String()))
		}
		if a.Key == "method" {
			switch a.Value.String() {
			case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
			default:
				a = slog.String("method", "OTHER")
			}
		}
		return a
	}})
	return slog.New(handler).With("service", "platformv-accounts"), nil
}

func SummaryInterval(value string) (time.Duration, error) {
	d, e := time.ParseDuration(value)
	if e != nil || d < 0 || (d > 0 && d < time.Second) || d > 24*time.Hour {
		return 0, errors.New("invalid log summary interval")
	}
	return d, nil
}
