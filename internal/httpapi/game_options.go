// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/observability"
	"blustone-platformv/internal/pushoptions"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

func (h Handler) gameOptions(w http.ResponseWriter, r *http.Request) {
	fail := func(code int) { observability.Result(r.Context(), code); reply(w, code, []any{}) }
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/x-www-form-urlencoded" || r.URL.RawQuery != "" {
		fail(2)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if r.ParseForm() != nil {
		fail(2)
		return
	}
	for _, values := range r.PostForm {
		if len(values) != 1 || strings.ContainsRune(values[0], 0) {
			fail(2)
			return
		}
	}
	id, err := strconv.ParseUint(r.PostForm.Get("pvid"), 10, 32)
	_, marketErr := strconv.ParseUint(r.PostForm.Get("market"), 10, 31)
	otp := r.PostForm.Get("otp")
	if err != nil || id == 0 || marketErr != nil || (r.PostForm.Get("app_code") != h.Config.AppCode && !h.Service.AllowsApp(r.PostForm.Get("app_code"))) || r.PostForm.Get("app_ver") == "" || len(r.PostForm.Get("app_ver")) > 64 || len(otp) < 1 || len(otp) > 255 {
		fail(2)
		return
	}
	writing := r.URL.Path == "/push/SetOption"
	if r.PostForm.Has("option") != writing {
		fail(2)
		return
	}
	var patch []pushoptions.Option
	if writing {
		patch, err = pushoptions.Parse([]byte(r.PostForm.Get("option")))
		if err != nil {
			fail(2)
			return
		}
	}
	if h.GameOptions == nil {
		fail(14)
		return
	}
	rows, err := h.GameOptions(accounts.WithApp(r.Context(), r.PostForm.Get("app_code")), uint32(id), otp, patch, writing)
	if errors.Is(err, accounts.ErrCredentials) || errors.Is(err, accounts.ErrFrozen) {
		fail(3)
		return
	}
	if errors.Is(err, pushoptions.ErrInput) {
		fail(2)
		return
	}
	if err != nil {
		fail(14)
		return
	}
	observability.Result(r.Context(), 1)
	reply(w, 1, rows)
}
