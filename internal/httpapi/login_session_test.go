// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"blustone-platformv/internal/accounts"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func authenticateAdapter(h *Handler, r *http.Request) {
	const uri = "spiffe://test/adapter"
	h.Config.TransportIdentities = []string{uri}
	name, _ := url.Parse(uri)
	leaf := &x509.Certificate{URIs: []*url.URL{name}}
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
	r.Header.Set("X-Blustone-Session", strings.Repeat("ab", 32))
}

func TestFamilyOnlyFromPlatformAdapter(t *testing.T) {
	const name = "spiffe://test/adapter"
	uri, _ := url.Parse(name)
	leaf := &x509.Certificate{URIs: []*url.URL{uri}}
	r := httptest.NewRequest("POST", "/v2/account/Login", nil)
	allow := []string{name}
	reject := func(list []string) {
		t.Helper()
		if _, e := loginContext(r, 4, list); e == nil {
			t.Fatal("untrusted binding accepted")
		}
	}
	reject(nil)
	reject(allow)
	r.Header.Set("X-Blustone-Session", strings.Repeat("ab", 32))
	reject(allow)
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
	reject(nil)
	reject([]string{"spiffe://test/other"})
	ctx, e := loginContext(r, 4, allow)
	if e != nil {
		t.Fatal(e)
	}
	if f, ok := accounts.Family(ctx); !ok || f[0] != 0xab || accounts.SelectedServer(ctx) != 4 {
		t.Fatal("missing family")
	}
	r.Header.Add("X-Blustone-Session", strings.Repeat("ab", 32))
	reject(allow)
	r.Header.Set("X-Blustone-Session", "wrong")
	reject(allow)
}
