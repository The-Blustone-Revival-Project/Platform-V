// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAccountBackendRequiresHybridAuthenticatedConnection(t *testing.T) {
	// This disposable self-signed identity is trusted only by this test's peers.
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	issued, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(issued)
	pair := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	s.TLS = backendTLS(pair, roots)
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.StartTLS()
	defer s.Close()
	for _, test := range []struct {
		name     string
		curve    tls.CurveID
		identity bool
		allowed  bool
	}{
		{"hybrid", tls.SecP384r1MLKEM1024, true, true},
		{"classical", tls.CurveP384, true, false},
		{"unauthenticated", tls.SecP384r1MLKEM1024, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, CurvePreferences: []tls.CurveID{test.curve}}
			if test.identity {
				c.Certificates = []tls.Certificate{pair}
			}
			tr := &http.Transport{TLSClientConfig: c}
			defer tr.CloseIdleConnections()
			r, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Get(s.URL)
			if !test.allowed {
				if err == nil {
					r.Body.Close()
					t.Fatal("forbidden handshake accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer r.Body.Close()
			if r.StatusCode != 204 || r.TLS.CurveID != tls.SecP384r1MLKEM1024 || len(r.TLS.VerifiedChains) == 0 {
				t.Fatal("hybrid authenticated TLS not established")
			}
		})
	}
}
