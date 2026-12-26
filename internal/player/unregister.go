// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/observability"
	"context"
	"database/sql"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

// Unregister authenticates and erases credentials in the same transaction.
// A durable request drives owned-server anonymization and profile cleanup.
// When configured, audience-specific erasure messages commit in this same
// transaction; independent services consume them asynchronously.
func (s *Service) Unregister(ctx context.Context, id uint32, otp string) error {
	servers, err := s.Servers(ctx)
	if err != nil {
		return err
	}
	return s.change(ctx, func(st *State, tx *sql.Tx) error {
		if _, err := s.Store.VerifyOTPTx(ctx, tx, s.requestApp(ctx), id, otp, s.now()); err != nil {
			return err
		}
		actor := ""
		identity := Identity{PVID: id}
		for key, linked := range st.Links {
			if linked.PVID == id {
				actor, identity = key, linked
				break
			}
		}
		if actor != "" {
			if err := s.Registry.CanEraseOwner(ctx, actor); err != nil {
				return err
			}
		}
		_, err := s.dataRequestIdentity(ctx, tx, st, actor, identity, "deletion", id, servers)
		return err
	})
}

// UnregisterHandler is a decoded backend endpoint, exposed publicly only
// through protected transport. Confirmation belongs to the initiating UI:
// the recovered native form contains PVID/OTP, not a confirmation field.
func (s *Service) UnregisterHandler(w http.ResponseWriter, r *http.Request) {
	observability.Operation(r.Context(), "account_deletion")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	code := 2
	defer func() {
		observability.Result(r.Context(), code)
		send(w, 200, map[string]any{"result_code": code, "ret_data": map[string]any{}})
	}()
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/x-www-form-urlencoded" || r.URL.RawQuery != "" {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if r.ParseForm() != nil {
		return
	}
	for _, values := range r.PostForm {
		if len(values) != 1 || strings.ContainsRune(values[0], '\x00') {
			return
		}
	}
	id, err := strconv.ParseUint(r.PostForm.Get("pvid"), 10, 32)
	if err != nil || id == 0 || (r.PostForm.Get("app_code") != s.AccountsApp() && !s.Accounts.AllowsApp(r.PostForm.Get("app_code"))) || len(r.PostForm.Get("otp")) == 0 || len(r.PostForm.Get("otp")) > 255 {
		return
	}
	err = s.Unregister(accounts.WithApp(r.Context(), r.PostForm.Get("app_code")), uint32(id), r.PostForm.Get("otp"))
	switch {
	case err == nil:
		code = 1
	case errors.Is(err, accounts.ErrCredentials), errors.Is(err, accounts.ErrFrozen):
		code = 3
	default:
		code = 14
	}
}
