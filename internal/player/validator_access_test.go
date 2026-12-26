// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const testGameIdentity = "spiffe://blustone.local/game/classic"

func configureTestValidator(t *testing.T, s *Service, accepted bool) Validator {
	t.Helper()
	a := registry.OperatorAgreement{URL: "https://platform.example/operator-v1.html", Version: "1", SHA256: strings.Repeat("a", 64)}
	if err := s.Registry.Repo.System(context.Background(), func(st *registry.State) error {
		st.Roles["2001"] = registry.ServerOwner
		st.Settings.OperatorAgreement = &a
		st.Servers[4] = registry.Server{ID: 4, Owner: "2001"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if accepted {
		st, err := s.Registry.Repo.Read(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.Registry.AcceptAgreement(context.Background(), registry.Command{Actor: "2001", Expected: st.Revision, Key: "accept-game", Action: "server.agreement.accept", Target: "4", Now: s.now()}, 4, a.Version, a.SHA256)
		if err != nil {
			t.Fatal(err)
		}
	}
	return Validator{Service: s, Identities: registry.Identities{testGameIdentity: {"validate"}, "spiffe://blustone.local/natara": {"manage"}}, Bindings: ValidatorBindings{testGameIdentity: {ServerID: 4, Owner: "2001"}}}
}

func TestValidatorBindingsRejectAmbiguousOrOverprivilegedConfiguration(t *testing.T) {
	ids := registry.Identities{testGameIdentity: {"validate"}, "spiffe://blustone.local/admin": {"validate", "manage"}}
	for _, raw := range []string{`null`, `[]`, `{"https://bad":{"server_id":4,"owner_discord_id":"2001"}}`, `{"spiffe://blustone.local/game/classic":{"server_id":0,"owner_discord_id":"2001"}}`, `{"spiffe://blustone.local/game/classic":{"server_id":4,"owner_discord_id":"02001"}}`, `{"spiffe://blustone.local/admin":{"server_id":4,"owner_discord_id":"2001"}}`, `{"spiffe://blustone.local/game/classic":{"server_id":4,"server_id":5,"owner_discord_id":"2001"}}`} {
		if _, err := ParseValidatorBindings([]byte(raw), ids); err == nil {
			t.Fatal("accepted invalid binding", raw)
		}
	}
	if _, err := ParseValidatorBindings([]byte(`{"spiffe://blustone.local/game/classic":{"server_id":4,"owner_discord_id":"2001"}}`), ids); err != nil {
		t.Fatal(err)
	}
}

func TestValidatorAuthorizationTracksAgreementOwnerAndRevocation(t *testing.T) {
	s := fixture(t)
	h := configureTestValidator(t, s, false)
	r := trustedRequest("POST", "", `{}`, "")
	u, _ := url.Parse(testGameIdentity)
	r.TLS.PeerCertificates[0].URIs = []*url.URL{u}
	check := func(want bool) {
		t.Helper()
		err := h.Authorize(context.Background(), r.TLS)
		if (err == nil) != want {
			t.Fatalf("authorized=%v want=%v err=%v", err == nil, want, err)
		}
	}
	check(false)
	st, _ := s.Registry.Repo.Read(context.Background())
	a := *st.Settings.OperatorAgreement
	_, err := s.Registry.AcceptAgreement(context.Background(), registry.Command{Actor: "2001", Expected: st.Revision, Key: "accept", Action: "server.agreement.accept", Target: "4", Now: s.now()}, 4, a.Version, a.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	check(true)
	change := func(fn func(*registry.State)) {
		t.Helper()
		if err := s.Registry.Repo.System(context.Background(), func(st *registry.State) error { fn(st); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	// A second server's acceptance cannot activate an unbound first server.
	change(func(st *registry.State) {
		v := st.Servers[4]
		v.AgreementAcceptance = nil
		st.Servers[4] = v
		v.ID = 5
		v.AgreementAcceptance = &registry.AgreementAcceptance{OperatorAgreement: a, Owner: "2001", AcceptedAt: s.now()}
		st.Servers[5] = v
	})
	check(false)
	change(func(st *registry.State) {
		v := st.Servers[4]
		v.AgreementAcceptance = &registry.AgreementAcceptance{OperatorAgreement: a, Owner: "2001", AcceptedAt: s.now()}
		st.Servers[4] = v
	})
	check(true)
	change(func(st *registry.State) {
		v := st.Servers[4]
		v.Owner = "3003"
		v.AgreementAcceptance.Owner = "3003"
		st.Servers[4] = v
		st.Roles["3003"] = registry.ServerOwner
	})
	check(false) // A new owner's acceptance must not reactivate the old certificate.
	change(func(st *registry.State) {
		v := st.Servers[4]
		v.Owner = "2001"
		v.AgreementAcceptance.Owner = "2001"
		v.Disabled = true
		st.Servers[4] = v
	})
	check(false)
	change(func(st *registry.State) {
		v := st.Servers[4]
		v.Disabled = false
		st.Servers[4] = v
		delete(st.Roles, "2001")
	})
	check(false)
	change(func(st *registry.State) { st.Roles["2001"] = registry.ServerOwner; st.Settings.OperatorAgreement = nil })
	check(false)
	delete(h.Bindings, testGameIdentity)
	check(false)
}

func TestValidatorTLSAndEstablishedConnectionFailClosed(t *testing.T) {
	s := fixture(t)
	h := configureTestValidator(t, s, false)
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(testGameIdentity)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, URIs: []*url.URL{u}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	pair := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	server := httptest.NewUnstartedServer(h)
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, CurvePreferences: []tls.CurveID{tls.SecP384r1MLKEM1024}, VerifyConnection: h.VerifyConnection}
	server.StartTLS()
	defer server.Close()
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{pair}, CurvePreferences: []tls.CurveID{tls.SecP384r1MLKEM1024}}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	post := func() (*http.Response, error) {
		return client.Post(server.URL+"/internal/accounts/v1/resolve-player-context", "application/json", strings.NewReader(`{}`))
	}
	if response, err := post(); err == nil {
		response.Body.Close()
		t.Fatal("unaccepted game established TLS")
	}
	st, _ := s.Registry.Repo.Read(context.Background())
	a := *st.Settings.OperatorAgreement
	_, err = s.Registry.AcceptAgreement(context.Background(), registry.Command{Actor: "2001", Expected: st.Revision, Key: "accept-tls", Action: "server.agreement.accept", Target: "4", Now: s.now()}, 4, a.Version, a.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	response, err := post()
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode != 400 {
		t.Fatal("accepted certificate did not reach request validation", response.StatusCode)
	}
	if err = s.Registry.Repo.System(context.Background(), func(st *registry.State) error {
		a := *st.Settings.OperatorAgreement
		a.Version = "2"
		st.Settings.OperatorAgreement = &a
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	response, err = post()
	if err != nil {
		t.Fatal("expected existing connection", err)
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatal("keep-alive bypassed revoked agreement", response.StatusCode)
	}
	tr.CloseIdleConnections()
	if response, err := post(); err == nil {
		response.Body.Close()
		t.Fatal("new TLS connection bypassed revoked agreement")
	}
	// A registry outage must never fall back to trusting the certificate alone.
	s.Registry = nil
	if response, err := post(); err == nil {
		response.Body.Close()
		t.Fatal("registry unavailable allowed TLS")
	}
}
