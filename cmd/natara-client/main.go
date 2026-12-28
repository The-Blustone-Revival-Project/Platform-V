// SPDX-License-Identifier: GPL-3.0-only

// natara-client is a small TLS-capable bridge for a bot runtime whose TLS
// library cannot negotiate the service's required hybrid key exchange. It
// accepts JSON on stdin and returns one structured HTTP result on stdout.
package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

func run() error {
	base := flag.String("base-url", "https://accounts:8091", "Natara API origin")
	ca := flag.String("ca-file", "", "PV trust bundle")
	cert := flag.String("cert-file", "", "Natara client certificate")
	key := flag.String("key-file", "", "Natara private key file")
	actor := flag.String("actor", "", "Discord user ID")
	method := flag.String("method", "GET", "HTTP method")
	path := flag.String("path", "/internal/natara/v1/me", "API path, optionally with catalog language query")
	revision := flag.String("revision", "", "Numeric configuration revision for If-Match")
	idempotency := flag.String("idempotency-key", "", "Discord interaction or durable operation ID")
	flag.Parse()
	u, e := url.Parse(*base)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("invalid HTTPS origin")
	}
	p, e := url.Parse(*path)
	if e != nil || p.IsAbs() || p.Host != "" || (!strings.HasPrefix(p.Path, "/internal/natara/v1/") && p.Path != "/internal/accounts/v1/resolve-player-context" && !strings.HasPrefix(p.Path, "/internal/services/v1/messages/")) || p.Fragment != "" {
		return fmt.Errorf("invalid API path")
	}
	pair, e := tls.LoadX509KeyPair(*cert, *key)
	if e != nil {
		return fmt.Errorf("cannot load Natara identity")
	}
	pem, e := os.ReadFile(*ca)
	roots := x509.NewCertPool()
	if e != nil || !roots.AppendCertsFromPEM(pem) {
		return fmt.Errorf("cannot load PV trust bundle")
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.SecP384r1MLKEM1024}, RootCAs: roots, Certificates: []tls.Certificate{pair}}, TLSHandshakeTimeout: 5 * time.Second}
	defer tr.CloseIdleConnections()
	var body io.Reader
	if *method != "GET" {
		limit := 128 << 10
		if p.Path == "/internal/services/v1/messages/export" {
			limit = 2 << 20
		}
		data, e := io.ReadAll(io.LimitReader(os.Stdin, int64(limit)+1))
		if e != nil || len(data) > limit {
			return fmt.Errorf("invalid or oversized stdin")
		}
		body = strings.NewReader(string(data))
	}
	req, e := http.NewRequest(*method, *base+*path, body)
	if e != nil {
		return e
	}
	if *actor != "" {
		req.Header.Set("X-Discord-User-ID", *actor)
	}
	if *method != "GET" {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", *idempotency)
		if *revision != "" {
			req.Header.Set("If-Match", `"`+*revision+`"`)
		}
	}
	c := &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, e := c.Do(req)
	if e != nil {
		return fmt.Errorf("PV request failed (check trust, identity, host and hybrid TLS support)")
	}
	defer r.Body.Close()
	limit := int64(8 << 20)
	// 32 MiB ZIP plus base64 expansion and the JSON envelope.
	if *method == "GET" && strings.HasSuffix(p.Path, "/export") {
		limit = 44 << 20
	}
	data, e := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if e != nil || int64(len(data)) > limit || !json.Valid(data) {
		return fmt.Errorf("invalid PV response")
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"status": r.StatusCode, "etag": r.Header.Get("ETag"), "idempotency_replayed": r.Header.Get("Idempotency-Replayed") == "true", "body": json.RawMessage(data)})
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
