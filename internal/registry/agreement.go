// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"context"
	"encoding/hex"
	"strings"
	"time"
)

// Validator access follows the accepting owner, not merely the stable server ID.
// Health and scheduled maintenance do not revoke this service identity: ongoing
// game operations must not lose credential access because a probe failed.
func (s *Service) AuthorizeValidator(ctx context.Context, id int32, owner string) error {
	if s == nil || s.Repo == nil {
		return ErrUnavailable
	}
	st, err := s.Repo.Read(ctx)
	if err != nil {
		return err
	}
	v, ok := st.Servers[id]
	if !ok || v.Disabled || v.Erased || v.Owner != owner ||
		(st.Roles[owner] != ServerOwner && st.Roles[owner] != PVOwner) || !agreementAccepted(st, v) {
		return fail(403, "validator_inactive", "Game service access requires current-owner agreement acceptance")
	}
	if s.OwnerAvailable != nil {
		available, err := s.OwnerAvailable(ctx, owner)
		if err != nil {
			return err
		}
		if !available {
			return fail(403, "validator_inactive", "Game service owner is unavailable")
		}
	}
	return nil
}

func (a OperatorAgreement) valid() bool {
	digest, err := hex.DecodeString(a.SHA256)
	return validURL(a.URL) && strings.TrimSpace(a.Version) == a.Version && len(a.Version) > 0 && len(a.Version) <= 128 && err == nil && len(digest) == 32 && a.SHA256 == strings.ToLower(a.SHA256)
}

// The current agreement is platform policy. Missing configuration or a legacy
// record without acceptance fails closed; a healthy probe cannot bypass it.
func agreementAccepted(st State, v Server) bool {
	a, receipt := st.Settings.OperatorAgreement, v.AgreementAcceptance
	return a != nil && a.valid() && receipt != nil && receipt.Owner == v.Owner && receipt.OperatorAgreement == *a
}
func agreementClientState(st State, v Server, now time.Time) int {
	if !agreementAccepted(st, v) {
		return 5
	}
	return v.ClientState(now)
}
func agreementView(st State, v Server, now time.Time) map[string]any {
	result := View(v, now)
	result["operator_agreement_accepted"] = agreementAccepted(st, v)
	result["client_state"] = agreementClientState(st, v, now)
	return result
}

// Natara asserts the authenticated Discord actor. Even a PV Owner cannot accept
// on behalf of a different server owner. State, receipt and audit commit together.
func (s *Service) AcceptAgreement(ctx context.Context, c Command, id int32, version, digest string) (Reply, error) {
	return s.Repo.Change(ctx, c, func(st *State) (any, error) {
		v, err := owned(st, c.Actor, id)
		if err != nil {
			return nil, err
		}
		if v.Owner != c.Actor {
			return nil, fail(403, "owner_acceptance_required", "Only the current server owner may accept")
		}
		a := st.Settings.OperatorAgreement
		if a == nil || !a.valid() {
			return nil, fail(503, "operator_agreement_unavailable", "Operator agreement is not configured")
		}
		if a.Version != version || a.SHA256 != digest {
			return nil, fail(409, "operator_agreement_changed", "Show the current agreement and request acceptance again")
		}
		// Repeated acceptance with a fresh operation ID does not rewrite the receipt.
		if !agreementAccepted(*st, v) {
			v.AgreementAcceptance = &AgreementAcceptance{*a, c.Actor, c.Now}
			v.UpdatedAt = c.Now
			st.Servers[id] = v
		}
		return agreementView(*st, v, c.Now), nil
	})
}
