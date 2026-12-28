// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"context"
	"encoding/hex"
	"net/http"
	"slices"

	"blustone-platformv/internal/accounts"
)

// A configured platform adapter must supply exactly one family over its
// own verified mTLS identity. The public form cannot supply a binding.
func loginContext(r *http.Request, world int32, allowed []string) (context.Context, error) {
	ctx := accounts.WithServerSelection(r.Context(), world)
	headers := r.Header.Values("X-Blustone-Session")
	if len(headers) != 1 || len(headers[0]) != 64 || !TransportIdentity(r, allowed) {
		return nil, accounts.ErrCredentials
	}
	var secret [32]byte
	if _, err := hex.Decode(secret[:], []byte(headers[0])); err != nil || secret == [32]byte{} {
		return nil, accounts.ErrCredentials
	}
	return accounts.WithFamily(ctx, secret), nil
}

// TransportIdentity checks the mTLS peer on the private backend listener.
func TransportIdentity(r *http.Request, allowed []string) bool {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 {
		return false
	}
	uris := r.TLS.PeerCertificates[0].URIs
	return len(uris) == 1 && slices.Contains(allowed, uris[0].String())
}
func WebLaunchContext(r *http.Request, allowed []string) (context.Context, error) {
	return loginContext(r, 0, allowed)
}
