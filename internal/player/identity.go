// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/mailbox"
	"blustone-platformv/internal/region"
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

type PlayerContext struct {
	WorldContext socialRow `json:"world_context"`
	Valid        bool      `json:"valid"`
	PVID         uint32    `json:"pvid"`
	DisplayName  string    `json:"display_name"`
	ProfileURL   string    `json:"profile_url"`
}

func (s *Service) gameApp(world int32) string {
	if app := s.Accounts.WorldApp(world); app != "" {
		return app
	}
	return s.AccountsApp()
}

// ResolvePlayerContext verifies one credential and reads the player and
// world data in one transaction. The caller supplies its authorized world.
func (s *Service) ResolvePlayerContext(ctx context.Context, id uint32, otp string, world int32, alias string, omitFriends bool, profiles ...uint32) (PlayerContext, error) {
	var result PlayerContext
	if world <= 0 {
		return result, accounts.ErrCredentials
	}
	data, e := s.newContext(ctx, id, world)
	if e != nil {
		return result, e
	}
	e = s.change(ctx, func(st *State, tx *sql.Tx) error {
		now := s.now()
		if _, e := s.Store.ValidateGameTx(ctx, tx, s.gameApp(world), id, world, otp, alias, now); e != nil {
			return e
		}
		prefs, err := region.Load(ctx, tx, id, now)
		if err != nil {
			return err
		}
		if clock := prefs.Clock(now); clock != nil {
			data["activity_clock"] = clock
		}
		data["country_code"] = prefs.Country
		if e := fillContext(tx, id, world, data, omitFriends); e != nil {
			return e
		}
		if len(profiles) > 0 {
			if err := visibleProfiles(tx, id, world, s.gameApp(world), now.Unix(), profiles, data); err != nil {
				return err
			}
		}
		var nickname string
		if e := tx.QueryRowContext(ctx, "SELECT nickname FROM accounts WHERE pvid=?", id).Scan(&nickname); e != nil {
			return e
		}
		result = PlayerContext{WorldContext: data, Valid: true, PVID: id, DisplayName: nickname, ProfileURL: s.profileURL(Identity{})}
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
func validProof(raw json.RawMessage, otp *string, alias, op string) bool {
	if len(raw) > 0 {
		return alias == "" && op == "" && json.Unmarshal(raw, otp) == nil && len(*otp) > 0 && len(*otp) <= 255
	}
	return op == "/card_handler/RankUpEquipment" && len(alias) == 64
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
		if e != nil || !registry.ValidJSON(body) || decode(body, &req) != nil || req.Attachment != nil {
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
				send(w, 200, map[string]any{"world_id": b.ServerID, "validation_version": 3, "supply_authority": supplyAuthority(b.ServerID, b.Owner)})
				return
			}
		}
		w.WriteHeader(403)
		return
	}
	if r.URL.Path == "/internal/accounts/v1/daily-veteran" {
		if e != nil {
			w.WriteHeader(400)
			return
		}
		h.dailyVeteran(w, r, body)
		return
	}
	if r.URL.Path != "/internal/accounts/v1/resolve-player-context" {
		http.NotFound(w, r)
		return
	}
	var request struct {
		PVID        uint32          `json:"pvid"`
		OTP         json.RawMessage `json:"otp"`
		Alias       string          `json:"session,omitempty"`
		Operation   string          `json:"operation,omitempty"`
		Profiles    []uint32        `json:"profile_ids,omitempty"`
		OmitFriends bool            `json:"omit_friends,omitempty"`
	}
	var otp string
	if e != nil || !registry.ValidJSON(body) || decode(body, &request) != nil || request.PVID == 0 || len(request.Profiles) > 50 ||
		!validProof(request.OTP, &otp, request.Alias, request.Operation) {
		send(w, 400, map[string]string{"error": "invalid_request"})
		return
	}
	world := h.boundWorld(r)
	if world <= 0 {
		w.WriteHeader(403)
		return
	}
	result, e := h.Service.ResolvePlayerContext(r.Context(), request.PVID, otp, world, request.Alias, request.OmitFriends, request.Profiles...)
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

func (h Validator) boundWorld(r *http.Request) int32 {
	var world int32
	for _, uri := range r.TLS.PeerCertificates[0].URIs {
		if b, ok := h.Bindings[uri.String()]; ok && len(h.Identities[uri.String()]) != 0 {
			world = b.ServerID
			break
		}
	}
	return world
}
