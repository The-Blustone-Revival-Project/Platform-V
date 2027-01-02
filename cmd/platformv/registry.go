// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"blustone-platformv/internal/discovery"
	"blustone-platformv/internal/registry"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func csv(value string) []string {
	result := []string{}
	for _, s := range strings.Split(value, ",") {
		if s = strings.TrimSpace(s); s != "" {
			result = append(result, s)
		}
	}
	return result
}

// Registry startup is explicit: an isolated listener, exact service identities
// and a dedicated client trust bundle are required. ALLOW_INSECURE_HTTP never
// applies to Natara, and account-adapter certificates grant no management scope.
func registryRuntime(log *slog.Logger, api bool) (*registry.Service, *http.Server, func(), error) {
	if os.Getenv("NATARA_LISTEN_ADDR") == "" {
		return nil, nil, func() {}, nil
	}
	bad := errors.New("invalid Natara configuration")
	retention, e := registryAuditRetention(env("REGISTRY_AUDIT_RETENTION", "8760h"))
	if e != nil {
		return nil, nil, nil, bad
	}
	var identities registry.Identities
	var pair tls.Certificate
	var roots *x509.CertPool
	if api {
		b, e := os.ReadFile(os.Getenv("NATARA_IDENTITIES_FILE"))
		if e != nil || json.Unmarshal(b, &identities) != nil || identities == nil {
			return nil, nil, nil, bad
		}
		for name, scopes := range identities {
			u, e := url.Parse(name)
			if e != nil || u.Scheme != "spiffe" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
				return nil, nil, nil, bad
			}
			if len(scopes) == 0 {
				return nil, nil, nil, bad
			}
			for _, scope := range scopes {
				if !validRegistryScope(scope) {
					return nil, nil, nil, bad
				}
			}
		}
		// An explicit empty map or catalog-only map is valid: revoking Natara must
		// not prevent existing worlds, account routing or health checks from running.
		pair, e = tls.LoadX509KeyPair(env("NATARA_TLS_CERT_FILE", os.Getenv("TLS_CERT_FILE")), env("NATARA_TLS_KEY_FILE", os.Getenv("TLS_KEY_FILE")))
		if e != nil {
			return nil, nil, nil, bad
		}
		pem, e := os.ReadFile(os.Getenv("NATARA_CLIENT_CA_FILE"))
		roots = x509.NewCertPool()
		if e != nil || !roots.AppendCertsFromPEM(pem) {
			return nil, nil, nil, bad
		}
	}
	policy, e := registry.NewProbePolicy(csv(os.Getenv("HEALTH_ALLOWED_HOSTS")), csv(os.Getenv("HEALTH_ALLOWED_CIDRS")))
	if e != nil {
		return nil, nil, nil, bad
	}
	if ca := os.Getenv("HEALTH_CA_FILE"); ca != "" {
		pem, e := os.ReadFile(ca)
		if e != nil {
			return nil, nil, nil, bad
		}
		pool, e := x509.SystemCertPool()
		if e != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, nil, nil, bad
		}
		policy.TLS.RootCAs = pool
	}
	cert, key := os.Getenv("HEALTH_CLIENT_CERT_FILE"), os.Getenv("HEALTH_CLIENT_KEY_FILE")
	if cert != "" || key != "" {
		pair, e := tls.LoadX509KeyPair(cert, key)
		if e != nil {
			return nil, nil, nil, bad
		}
		policy.TLS.Certificates = []tls.Certificate{pair}
	}
	path := env("REGISTRY_SQLITE_PATH", filepath.Join(filepath.Dir(env("SQLITE_PATH", "/data/accounts.db")), "registry.db"))
	store, e := registry.Open(path, csv(os.Getenv("PV_OWNER_DISCORD_IDS")))
	if e != nil {
		return nil, nil, nil, e
	}
	service := &registry.Service{Repo: store, Probes: policy, AuditRetention: retention}
	if raw := os.Getenv("APPROVED_CHAT_URLS"); raw != "" {
		if json.Unmarshal([]byte(raw), &service.ApprovedChat) != nil {
			store.Close()
			return nil, nil, nil, bad
		}
		for world, urls := range service.ApprovedChat {
			if world <= 0 || urls.Validate() != nil {
				store.Close()
				return nil, nil, nil, bad
			}
		}
	}
	if !api {
		return service, nil, func() { _ = store.Close() }, nil
	}
	// Reload the shared discovery file on each read, keeping Natara's links
	// aligned with GetBaseInfo without another policy URL configuration surface.
	discoveryPath := os.Getenv("DISCOVERY_FILE")
	handler := registry.Handler{Service: service, Identities: identities, Log: log,
		PlatformMaintenance: func() *bool {
			cfg, err := discovery.Load(discoveryPath)
			if err != nil {
				return nil
			}
			return &cfg.Maintenance
		},
		Links: discovery.LinkHandler{Config: func() (discovery.Config, error) { return discovery.Load(discoveryPath) }}}
	server := &http.Server{Addr: os.Getenv("NATARA_LISTEN_ADDR"), Handler: handler, TLSConfig: backendTLS(pair, roots), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	return service, server, func() { _ = store.Close() }, nil
}

// Keep startup validation aligned with the independently enforced handler scopes.
func validRegistryScope(scope string) bool {
	switch scope {
	case "manage", "catalog", "validate", "notifications", "nickname_approve", "platform_mail":
		return true
	default:
		return false
	}
}

// Require a finite positive retention, expressed as a Go duration (hours/days
// must use hours: for example 8760h is 365 days). Zero never disables expiry.
func registryAuditRetention(value string) (time.Duration, error) {
	retention, err := time.ParseDuration(value)
	if err != nil || retention < time.Hour {
		return 0, errors.New("invalid audit retention")
	}
	return retention, nil
}
