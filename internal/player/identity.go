// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/registry"
	"context"
	"database/sql"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Discord profile metadata never replaces the explicitly chosen account nickname.
func validDisplayName(name string) bool {
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > 64 || strings.TrimSpace(name) == "" {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
func displayName(_ Identity, fallback string) string { return fallback }

type ValidationResult struct {
	Valid       bool   `json:"valid"`
	PVID        uint32 `json:"pvid"`
	DisplayName string `json:"display_name"`
	ProfileURL  string `json:"profile_url"`
}

// Credentials and returned metadata are read in one account transaction. No
// Discord request is needed during gameplay and no provider token is exposed.
func (s *Service) Validate(ctx context.Context, id uint32, otp string) (ValidationResult, error) {
	result := ValidationResult{}
	e := s.change(ctx, func(st *State, tx *sql.Tx) error {
		if _, e := s.Store.VerifyOTPTx(ctx, tx, s.AccountsApp(), id, otp, s.now()); e != nil {
			return e
		}
		var nickname string
		if e := tx.QueryRowContext(ctx, "SELECT nickname FROM accounts WHERE pvid=?", id).Scan(&nickname); e != nil {
			return e
		}
		result = ValidationResult{Valid: true, PVID: id, DisplayName: nickname, ProfileURL: s.profileURL(Identity{})}
		for _, v := range st.Links {
			if v.PVID == id {
				result.DisplayName = displayName(v, nickname)
				result.ProfileURL = s.profileURL(v)
				break
			}
		}
		return nil
	})
	return result, e
}

type Validator struct {
	Service    *Service
	Identities registry.Identities
	Bindings   ValidatorBindings
}

func (h Validator) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.Identities.Allows(r.TLS, "validate") {
		send(w, 403, map[string]string{"error": "validation_scope_required"})
		return
	}
	if err := h.Authorize(r.Context(), r.TLS); err != nil {
		var fault *registry.Fault
		if errors.Is(err, errValidatorInactive) || (errors.As(err, &fault) && fault.Status == 403) {
			send(w, 403, map[string]string{"error": "validator_inactive"})
		} else {
			send(w, 503, map[string]string{"error": "service_unavailable"})
		}
		return
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || media != "application/json" || r.URL.RawQuery != "" {
		send(w, 400, map[string]string{"error": "invalid_request"})
		return
	}
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if r.URL.Path == "/internal/accounts/v1/notifications" {
		if e != nil {
			send(w, 400, map[string]string{"error": "invalid_request"})
			return
		}
		h.gameNotice(w, r, body)
		return
	}
	var request struct {
		PVID uint32 `json:"pvid"`
		OTP  string `json:"otp"`
	}
	if e != nil || !registry.ValidJSON(body) || decode(body, &request) != nil || request.PVID == 0 || len(request.OTP) < 1 || len(request.OTP) > 255 {
		send(w, 400, map[string]string{"error": "invalid_request"})
		return
	}
	result, e := h.Service.Validate(r.Context(), request.PVID, request.OTP)
	if errors.Is(e, accounts.ErrCredentials) || errors.Is(e, accounts.ErrFrozen) {
		send(w, 401, map[string]bool{"valid": false})
		return
	}
	if e != nil {
		send(w, 503, map[string]string{"error": "service_unavailable"})
		return
	}
	send(w, 200, result)
}
