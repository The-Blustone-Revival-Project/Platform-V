// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/mailbox"
	"blustone-platformv/internal/observability"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

func (h Handler) mail(w http.ResponseWriter, r *http.Request) {
	op := strings.TrimPrefix(r.URL.Path, "/message/")
	switch op {
	case "GetUnreadCount", "GetReceivedList", "GetSentList", "Send", "Read", "Archive", "RemoveReceived", "RemoveSent", "TakeAttachment":
	default:
		http.NotFound(w, r)
		return
	}
	fail := func(code int) { observability.Result(r.Context(), code); reply(w, code, map[string]any{}) }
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

	mail := *h.Mail
	mail.App = r.PostForm.Get("app_code")
	result, err := mail.Native(r.Context(), uint32(id), otp, op, r.PostForm)
	switch {
	case errors.Is(err, accounts.ErrCredentials) || errors.Is(err, accounts.ErrFrozen):
		fail(3)
	case errors.Is(err, mailbox.Invalid):
		fail(2)
	case err != nil:
		fail(14)
	default:
		observability.Result(r.Context(), 1)
		reply(w, 1, result)
	}
}
