// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ProbePolicy is operator configuration, not editable by server owners. Exact
// hosts constrain destinations; DNS answers are checked at connect time to
// prevent a permitted name rebinding to an unapproved private address.
type ProbePolicy struct {
	Hosts    map[string]bool
	Networks []netip.Prefix
	TLS      *tls.Config
}

func originHost(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}
func NewProbePolicy(hosts, cidrs []string) (*ProbePolicy, error) {
	p := &ProbePolicy{Hosts: map[string]bool{}, TLS: &tls.Config{MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.SecP384r1MLKEM1024}}}
	for _, h := range hosts {
		if h == "" {
			continue
		}
		u, e := url.Parse("https://" + h)
		if e != nil || u.Hostname() == "" || u.Path != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("invalid probe host")
		}
		p.Hosts[originHost(u)] = true
	}
	for _, c := range cidrs {
		if c == "" {
			continue
		}
		prefix, e := netip.ParsePrefix(c)
		if e != nil {
			return nil, e
		}
		p.Networks = append(p.Networks, prefix.Masked())
	}
	return p, nil
}
func (p *ProbePolicy) AllowsURL(value string) bool {
	u, e := url.Parse(value)
	return e == nil && validURL(value) && p.Hosts[originHost(u)]
}
func (p *ProbePolicy) allowsIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, network := range p.Networks {
		if network.Contains(ip) {
			return true
		}
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	// Exclude shared-address, benchmarking, documentation and special IPv4
	// destinations that are not covered by netip's RFC1918 classification.
	for _, v := range []string{"0.0.0.0/8", "240.0.0.0/4", "100.64.0.0/10", "198.18.0.0/15", "192.0.0.0/24", "192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", "2001:db8::/32", "fec0::/10", "64:ff9b::/96", "64:ff9b:1::/48", "2002::/16", "2001::/32"} {
		if netip.MustParsePrefix(v).Contains(ip) {
			return false
		}
	}
	return true
}
func (p *ProbePolicy) transport() *http.Transport {
	return &http.Transport{Proxy: nil, TLSClientConfig: p.TLS.Clone(), TLSHandshakeTimeout: 5 * time.Second, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, e := net.SplitHostPort(address)
			if e != nil {
				return nil, e
			}
			if !p.Hosts[net.JoinHostPort(strings.ToLower(host), port)] {
				return nil, fmt.Errorf("probe host not allowed")
			}
			ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if e != nil {
				return nil, e
			}
			var last error
			for _, ip := range ips {
				if !p.allowsIP(ip) {
					continue
				}
				var d net.Dialer
				c, e := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if e == nil {
					return c, nil
				}
				last = e
			}
			if last != nil {
				return nil, last
			}
			return nil, fmt.Errorf("no allowed probe address")
		}}
}

// CheckHealth performs bounded, non-redirecting GETs. Unknown starts in effective
// maintenance and needs the configured recovery successes before admission.
func (s *Service) CheckHealth(ctx context.Context, log *slog.Logger) error {
	st, e := s.Repo.Read(ctx)
	if e != nil {
		return e
	}
	transport := s.Probes.transport()
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: time.Duration(st.Settings.Health.TimeoutSeconds) * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, v := range st.Servers {
		if v.Disabled {
			continue
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return ctx.Err()
		}
		wg.Add(1)
		go func(v Server) {
			defer wg.Done()
			defer func() { <-sem }()
			good := false
			if s.Probes.AllowsURL(v.HealthCheckURL) {
				req, e := http.NewRequestWithContext(ctx, "GET", v.HealthCheckURL, nil)
				if e == nil {
					req.Header.Set("Cache-Control", "no-cache")
					req.Header.Set("Pragma", "no-cache")
					r, e := client.Do(req)
					if e == nil {
						good = r.StatusCode == http.StatusOK
						_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1024))
						r.Body.Close()
					}
				}
			}
			if ctx.Err() != nil {
				return
			}
			if e := s.HealthResult(ctx, v.ID, v.Health.Generation, good, s.now()); e != nil {
				log.Error("registry_health_store_failure", "server_id", v.ID)
			} else {
				log.Info("registry_health_probe", "server_id", v.ID, "ready", good)
			}
		}(v)
	}
	wg.Wait()
	return nil
}

// RunHealth also maintains audit retention at startup and hourly, independently
// of administrative traffic and the configured health-probe interval.
func (s *Service) RunHealth(ctx context.Context, log *slog.Logger) {
	housekeeping := time.NewTicker(time.Hour)
	defer housekeeping.Stop()
	s.cleanAudit(ctx, log)
	for ctx.Err() == nil {
		if e := s.CheckHealth(ctx, log); e != nil && ctx.Err() == nil {
			log.Error("registry_health_round_failed")
		}
		st, e := s.Repo.Read(ctx)
		delay := 30 * time.Second
		if e == nil {
			delay = time.Duration(st.Settings.Health.IntervalSeconds) * time.Second
		}
		timer := time.NewTimer(delay)
	wait:
		for {
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-housekeeping.C:
				s.cleanAudit(ctx, log)
			case <-timer.C:
				break wait
			}
		}
	}
}

const DefaultAuditRetention = 365 * 24 * time.Hour

func (s *Service) cleanAudit(ctx context.Context, log *slog.Logger) {
	retention := s.AuditRetention
	if retention <= 0 {
		retention = DefaultAuditRetention
	}
	count, err := s.Repo.PurgeAudit(ctx, s.now().Add(-retention))
	if err != nil {
		if ctx.Err() == nil {
			log.Error("registry_audit_cleanup_failed")
		}
		return
	}
	log.Info("registry_audit_cleanup", "removed", count)
}
