// SPDX-License-Identifier: GPL-3.0-only
package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func records(t *testing.T, b *bytes.Buffer) []map[string]any {
	t.Helper()
	out := []map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(b.String()), "\n") {
		if line == "" {
			continue
		}
		var v map[string]any
		if e := json.Unmarshal([]byte(line), &v); e != nil {
			t.Fatal(e)
		}
		out = append(out, v)
	}
	return out
}
func TestRequestMetadataExcludesPrivateContent(t *testing.T) {
	var b bytes.Buffer
	log, e := Logger(&b, "info")
	if e != nil {
		t.Fatal(e)
	}
	tracker := New(log)
	handler := tracker.Wrap("management", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RawQuery, "secret-query") {
			t.Fatal("handler lost query")
		}
		Result(r.Context(), 2005)
		Operation(r.Context(), "pv_export")
		w.Header().Set("Idempotency-Replayed", "true")
		w.Header().Set("Set-Cookie", "response-secret")
		w.WriteHeader(200)
		_, _ = w.Write([]byte("private-response"))
	}))
	r := httptest.NewRequest("POST", "https://example.invalid/internal/natara/v1/players/me/requests/private-id/export?secret-query", strings.NewReader("otp=request-secret"))
	r.Header.Set("Authorization", "Bearer secret-bearer")
	r.Header.Set("Cookie", "private-cookie")
	r.RemoteAddr = "192.0.2.55:1234"
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	tracker.Summary()
	if w.Body.String() != "private-response" {
		t.Fatal("response changed")
	}
	for _, secret := range []string{"secret-query", "private-id", "request-secret", "response-secret", "private-response", "secret-bearer", "private-cookie", "192.0.2.55"} {
		if strings.Contains(b.String(), secret) {
			t.Fatalf("log leaked %q", secret)
		}
	}
	rows := records(t, &b)
	v := rows[0]
	if v["route"] != "/internal/natara/v1/players/me/requests/{request_id}/export" || v["result_code"] != float64(2005) || v["outcome"] != "failure" || v["operation"] != "pv_export" || v["replayed"] != true || v["response_bytes"] != float64(16) || v["level"] != "INFO" {
		t.Fatalf("unexpected request record: %v", v)
	}
	if rows[1]["requests"] != float64(1) || rows[1]["errors"] != float64(1) || rows[1]["active_requests"] != float64(0) {
		t.Fatal(rows[1])
	}
}

func TestOutcomeAndNormalization(t *testing.T) {
	for _, tc := range []struct {
		status, code   int
		explicit, want string
	}{{200, 1, "", "success"}, {200, 3, "", "failure"}, {503, 0, "", "failure"}, {503, 0, "success", "failure"}, {303, 0, "failure", "failure"}, {303, 0, "cancelled", "cancelled"}} {
		var b bytes.Buffer
		log, _ := Logger(&b, "info")
		tracker := New(log)
		tracker.Wrap("browser", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tc.code != 0 {
				Result(r.Context(), tc.code)
			}
			Outcome(r.Context(), tc.explicit)
			w.WriteHeader(tc.status)
		})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("SECRET-METHOD", "/unknown/secret-value", nil))
		v := records(t, &b)[0]
		if v["outcome"] != tc.want || v["route"] != "unmatched" || v["method"] != "OTHER" {
			t.Fatal(v)
		}
	}
	for _, path := range []string{"/internal/natara/v1/servers/123/maintenance", "/profiles/private-photo"} {
		if Route(path) == path || Route(path) == "unmatched" {
			t.Fatal(path)
		}
	}
	if Route("/internal/natara/v1/servers//maintenance") != "unmatched" {
		t.Fatal("empty ID matched")
	}
}

func TestLoggerDropsUnknownAndGroupedAttributes(t *testing.T) {
	var b bytes.Buffer
	log, _ := Logger(&b, "info")
	log.Info("event", "otp", "private-otp", "actor", "private-discord-id", "error", context.Canceled, "route", "/unknown/private", "payload", map[string]string{"secret": "value"}, slog.Group("nested", slog.String("code", "nested-secret")))
	for _, secret := range []string{"private-otp", "private-discord-id", "private", "nested-secret", "context canceled"} {
		if strings.Contains(b.String(), secret) {
			t.Fatal(b.String())
		}
	}
	if _, e := Logger(&b, "invalid"); e == nil {
		t.Fatal("invalid level accepted")
	}
	for _, v := range []string{"0", "60s", "24h"} {
		if _, e := SummaryInterval(v); e != nil {
			t.Fatal(v, e)
		}
	}
	for _, v := range []string{"bad", "-1s", "1ms", "25h"} {
		if _, e := SummaryInterval(v); e == nil {
			t.Fatal(v)
		}
	}
}

func TestServerErrorRedactsRawDiagnostic(t *testing.T) {
	var b bytes.Buffer
	log, _ := Logger(&b, "info")
	ServerErrors(log).Print("TLS error from 192.0.2.99: secret handshake/panic detail")
	v := records(t, &b)[0]
	if v["msg"] != "http_server_error" || v["level"] != "WARN" || strings.Contains(b.String(), "192.0.2.99") || strings.Contains(b.String(), "secret") {
		t.Fatal(b.String())
	}
}

func TestConcurrentCountersAndCancelledSummary(t *testing.T) {
	var b bytes.Buffer
	log, _ := Logger(&b, "error") // Keep the test buffer write-free during concurrent requests.
	tracker := New(log)
	h := tracker.Wrap("backend", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { Result(r.Context(), 1); w.WriteHeader(200) }))
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/healthz", nil))
		}()
	}
	wg.Wait()
	if tracker.requests.Load() != 50 || tracker.active.Load() != 0 || tracker.failures.Load() != 0 {
		t.Fatal("incorrect counters")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() { tracker.Run(ctx, time.Hour); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("summary did not stop")
	}
	tracker.Run(context.Background(), 0)
}

func TestPanicIsCountedAndPropagated(t *testing.T) {
	var b bytes.Buffer
	log, _ := Logger(&b, "info")
	tracker := New(log)
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("panic swallowed")
			}
		}()
		tracker.Wrap("backend", http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("sensitive panic text") })).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/healthz", nil))
	}()
	v := records(t, &b)[0]
	if v["status"] != float64(500) || tracker.failures.Load() != 1 || strings.Contains(b.String(), "sensitive") {
		t.Fatal(v)
	}
}
