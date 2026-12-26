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
	if len(allowed) == 0 && len(headers) == 0 {
		return ctx, nil
	}
	if len(headers) != 1 || len(headers[0]) != 64 || r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 {
		return nil, accounts.ErrCredentials
	}
	uris := r.TLS.PeerCertificates[0].URIs
	if len(uris) != 1 || !slices.Contains(allowed, uris[0].String()) {
		return nil, accounts.ErrCredentials
	}
	var secret [32]byte
	if _, err := hex.Decode(secret[:], []byte(headers[0])); err != nil || secret == [32]byte{} {
		return nil, accounts.ErrCredentials
	}
	return accounts.WithFamily(ctx, secret), nil
}
