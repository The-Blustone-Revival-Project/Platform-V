// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/mailbox"
	"blustone-platformv/internal/registry"
	"context"
	"database/sql"
	"encoding/json"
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
	WorldContext socialRow `json:"world_context,omitempty"`
	Valid        bool      `json:"valid"`
	PVID         uint32    `json:"pvid"`
	DisplayName  string    `json:"display_name"`
	ProfileURL   string    `json:"profile_url"`
}

// Credentials and returned metadata are read in one account transaction. No
// Discord request is needed during gameplay and no provider token is exposed.
func (s *Service) Validate(ctx context.Context, id uint32, otp string) (ValidationResult, error) {
	return s.validateWorld(ctx, id, otp, 0)
}
func (s *Service) validateWorld(ctx context.Context, id uint32, otp string, world int32) (ValidationResult, error) {
	return s.validateRequest(ctx, id, otp, world, "", false, false)
}

func (s *Service) gameApp(world int32) string {
	if app := s.Accounts.WorldApp(world); app != "" {
		return app
	}
	return s.AccountsApp()
}

// Validation and optional context use one authorization decision and snapshot.
func (s *Service) validateRequest(ctx context.Context, id uint32, otp string, world int32, alias string, include, omitFriends bool) (ValidationResult, error) {
	var result ValidationResult
	var data socialRow
	if include {
		var e error
		data, e = s.newContext(ctx, id, world)
		if e != nil {
			return result, e
		}
	}
	e := s.change(ctx, func(st *State, tx *sql.Tx) error {
		if _, e := s.Store.ValidateGameTx(ctx, tx, s.gameApp(world), id, world, otp, alias, s.now()); e != nil {
			return e
		}
		if include {
			if e := fillContext(tx, id, world, data, omitFriends); e != nil {
				return e
			}
		}
		var nickname string
		if e := tx.QueryRowContext(ctx, "SELECT nickname FROM accounts WHERE pvid=?", id).Scan(&nickname); e != nil {
			return e
		}
		result = ValidationResult{WorldContext: data, Valid: true, PVID: id, DisplayName: nickname, ProfileURL: s.profileURL(Identity{})}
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

// Omitted and invalid credentials are different. An explicit blank, null or
// incorrect OTP can never fall back to the equipment-only session proof.
func validProof(raw json.RawMessage, otp *string, alias, op, path string, include bool) bool {
	if path != "/internal/accounts/v1/validate" && (path != "/internal/accounts/v1/world-context" || include) {
		return false
	}
	if len(raw) > 0 {
		return alias == "" && op == "" && json.Unmarshal(raw, otp) == nil && len(*otp) > 0 && len(*otp) <= 255
	}
	return path == "/internal/accounts/v1/validate" && op == "/card_handler/RankUpEquipment" && len(alias) == 64
}

type Validator struct {
	Service    *Service
	Identities registry.Identities
	Bindings   ValidatorBindings
}

func (h Validator) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/internal/platform/v1/mail" {
		if !h.Identities.Allows(r.TLS, "platform_mail") || h.Identities.Allows(r.TLS, "validate") {
			w.WriteHeader(403)
			return
		}
	} else {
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
	if r.URL.Path == "/internal/accounts/v1/mail" || r.URL.Path == "/internal/platform/v1/mail" {
		var req mailbox.Publish
		if e != nil || !registry.ValidJSON(body) || decode(body, &req) != nil {
			w.WriteHeader(400)
			return
		}
		var binding ValidatorBinding
		if r.URL.Path == "/internal/accounts/v1/mail" {
			for _, uri := range r.TLS.PeerCertificates[0].URIs {
				if b, ok := h.Bindings[uri.String()]; ok && len(h.Identities[uri.String()]) != 0 {
					binding = b
					break
				}
			}
			if binding.ServerID <= 0 {
				w.WriteHeader(403)
				return
			}
		}
		if h.Service == nil || h.Service.Mail == nil {
			w.WriteHeader(503)
			return
		}
		err := h.Service.Mail.Publish(r.Context(), binding.ServerID, binding.Owner, req)
		if errors.Is(err, mailbox.Invalid) {
			w.WriteHeader(400)
			return
		}
		if err != nil {
			w.WriteHeader(503)
			return
		}
		send(w, 202, map[string]bool{"accepted": true})
		return
	}
	if r.URL.Path == "/internal/accounts/v1/notifications" {
		if e != nil {
			send(w, 400, map[string]string{"error": "invalid_request"})
			return
		}
		h.gameNotice(w, r, body)
		return
	}
	if r.URL.Path == "/internal/accounts/v1/world-ready" {
		if e != nil || !registry.ValidJSON(body) || decode(body, &struct{}{}) != nil {
			w.WriteHeader(400)
			return
		}
		for _, uri := range r.TLS.PeerCertificates[0].URIs {
			if b, ok := h.Bindings[uri.String()]; ok && len(h.Identities[uri.String()]) != 0 {
				if h.Service.Store.Ping(r.Context()) != nil {
					w.WriteHeader(503)
					return
				}
				send(w, 200, map[string]int32{"world_id": b.ServerID, "validation_version": 2})
				return
			}
		}
		w.WriteHeader(403)
		return
	}
	var request struct {
		PVID        uint32          `json:"pvid"`
		OTP         json.RawMessage `json:"otp"`
		Alias       string          `json:"session,omitempty"`
		Operation   string          `json:"operation,omitempty"`
		OmitFriends bool            `json:"omit_friends,omitempty"`
		Include     bool            `json:"include_world_context,omitempty"`
	}
	var otp string
	if e != nil || !registry.ValidJSON(body) || decode(body, &request) != nil || request.PVID == 0 ||
		(request.OmitFriends && !request.Include) || !validProof(request.OTP, &otp, request.Alias, request.Operation, r.URL.Path, request.Include) {
		send(w, 400, map[string]string{"error": "invalid_request"})
		return
	}
	var world int32
	for _, uri := range r.TLS.PeerCertificates[0].URIs {
		if b, ok := h.Bindings[uri.String()]; ok && len(h.Identities[uri.String()]) != 0 {
			world = b.ServerID
			break
		}
	}
	if world <= 0 {
		w.WriteHeader(403)
		return
	}
	var result any
	if r.URL.Path == "/internal/accounts/v1/world-context" {
		result, e = h.Service.worldContext(r.Context(), request.PVID, otp, world)
	} else {
		result, e = h.Service.validateRequest(r.Context(), request.PVID, otp, world, request.Alias, request.Include, request.OmitFriends)
	}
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
