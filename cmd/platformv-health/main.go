// SPDX-License-Identifier: GPL-3.0-only
// platformv-health checks the private backend using its dedicated mTLS identity.
package main

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"os"
	"time"
)

func main() {
	pair, err := tls.LoadX509KeyPair(os.Getenv("HEALTH_CERT_FILE"), os.Getenv("HEALTH_KEY_FILE"))
	if err != nil {
		os.Exit(1)
	}
	raw, err := os.ReadFile(os.Getenv("HEALTH_CA_FILE"))
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(raw) {
		os.Exit(1)
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.SecP384r1MLKEM1024}, RootCAs: pool, Certificates: []tls.Certificate{pair}}}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	u := os.Getenv("HEALTH_URL")
	if u == "" {
		u = "https://accounts:8090/readyz"
	}
	r, err := c.Get(u)
	if err != nil {
		os.Exit(1)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		os.Exit(1)
	}
}
