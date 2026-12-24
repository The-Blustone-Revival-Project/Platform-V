// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"
	"context"
	"crypto/tls"
	"errors"
	"net/url"
	"time"
)

// These operator-provisioned bindings are not editable through Natara. Pinning
// the owner prevents a prior owner's certificate reviving after a transfer.
type ValidatorBinding struct {
	ServerID int32  `json:"server_id"`
	Owner    string `json:"owner_discord_id"`
}
type ValidatorBindings map[string]ValidatorBinding

func ParseValidatorBindings(raw []byte, identities registry.Identities) (ValidatorBindings, error) {
	var bindings ValidatorBindings
	bad := errors.New("invalid game validator bindings")
	if !registry.ValidJSON(raw) || decode(raw, &bindings) != nil || bindings == nil {
		return nil, bad
	}
	for name, binding := range bindings {
		u, err := url.Parse(name)
		scopes := identities[name]
		if err != nil || u.Scheme != "spiffe" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || binding.ServerID <= 0 || !registry.ValidDiscordID(binding.Owner) || len(scopes) != 1 || scopes[0] != "validate" {
			return nil, bad
		}
	}
	return bindings, nil
}

var errValidatorInactive = errors.New("game validator identity is inactive")

// Check game identities during TLS establishment as well as at the HTTP layer.
// Other service identities still pass through their existing route-level scopes.
func (h Validator) VerifyConnection(state tls.ConnectionState) error {
	if !h.Identities.Allows(&state, "validate") {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return h.Authorize(ctx, &state)
}

// Authorize runs both at TLS connection establishment and for every validation
// request. Keep-alive and resumed TLS connections cannot preserve stale access.
func (h Validator) Authorize(ctx context.Context, state *tls.ConnectionState) error {
	if !h.Identities.Allows(state, "validate") {
		return errValidatorInactive
	}
	var binding ValidatorBinding
	count := 0
	for _, uri := range state.PeerCertificates[0].URIs {
		scopes, recognized := h.Identities[uri.String()]
		if !recognized {
			continue
		}
		// A game certificate must not double as an administrative identity.
		if len(scopes) != 1 || scopes[0] != "validate" {
			return errValidatorInactive
		}
		v, ok := h.Bindings[uri.String()]
		if !ok {
			return errValidatorInactive
		}
		binding = v
		count++
	}
	if count != 1 {
		return errValidatorInactive
	}
	if h.Service == nil || h.Service.Registry == nil {
		return registry.ErrUnavailable
	}
	return h.Service.Registry.AuthorizeValidator(ctx, binding.ServerID, binding.Owner)
}
