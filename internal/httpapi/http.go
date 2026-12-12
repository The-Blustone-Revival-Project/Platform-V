// SPDX-License-Identifier: GPL-3.0-only

// Package httpapi implements the private, logical account backend consumed by
// transport. It does not perform PV encryption or provide service discovery.
package httpapi

import (
	"blustone-platformv/internal/accounts"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Server struct {
	ID              int32  `json:"id"`
	PublicURL       string `json:"public_url"`
	ResourceVersion uint64 `json:"resource_version"`
}
type Config struct {
	AppCode           string   `json:"app_code"`
	Servers           []Server `json:"servers"`
	NicknameConfirmed bool     `json:"nickname_confirmed"`
}

func (c Config) Validate() error {
	if c.AppCode == "" || len(c.Servers) == 0 {
		return errors.New("app code and servers required")
	}
	seen := map[int32]bool{}
	for _, s := range c.Servers {
		u, err := url.Parse(s.PublicURL)
		if s.ID <= 0 || seen[s.ID] || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("invalid server configuration")
		}
		seen[s.ID] = true
	}
	return nil
}

type Handler struct {
	Service accounts.Service
	Config  Config
	Log     *slog.Logger
}

func (h Handler) server(id int32) (Server, bool) {
	for _, s := range h.Config.Servers {
		if s.ID == id {
			return s, true
		}
	}
	return Server{}, false
}
func reply(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"result_code": code, "ret_data": data})
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
		if r.Method != "GET" {
			w.WriteHeader(405)
			return
		}
		if r.URL.Path == "/readyz" && h.Service.Repo.Ping(r.Context()) != nil {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(200)
		return
	}
	start := time.Now()
	route := "unmatched"
	code := 2
	defer func() {
		h.Log.Info("account_request", "route", route, "request_id", safeRequestID(r.Header.Get("X-Request-ID")), "result_code", code, "duration_ms", time.Since(start).Milliseconds())
	}()
	if r.URL.Path != "/v2/account/RegisterGuest" && r.URL.Path != "/v2/account/Login" {
		w.WriteHeader(404)
		return
	}
	route = r.URL.Path
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	mediaType, _, mediaErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if r.URL.RawQuery != "" || mediaErr != nil || mediaType != "application/x-www-form-urlencoded" {
		reply(w, 2, nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if r.ParseForm() != nil {
		reply(w, 2, nil)
		return
	}
	// Scalar fields must stay scalar. Never reinterpret duplicated credentials,
	// accept query-string credentials, or key guest restoration by device ID.
	for field, v := range r.PostForm {
		// The native login builder serializes is_over_write as one byte,
		// including NUL for false. It is ignored by these guest-only handlers;
		// credential and identifier fields must still reject embedded NULs.
		nativeFalse := field == "is_over_write" && len(v) == 1 && v[0] == "\x00"
		if len(v) != 1 || (strings.ContainsRune(v[0], 0) && !nativeFalse) {
			reply(w, 2, nil)
			return
		}
	}
	if r.PostForm.Get("app_code") != h.Config.AppCode || r.PostForm.Get("app_ver") == "" || r.PostForm.Get("platform") != "1" {
		reply(w, 2, nil)
		return
	}
	id, err := strconv.ParseInt(r.PostForm.Get("srv_id"), 10, 32)
	if err != nil {
		reply(w, 2, nil)
		return
	}
	server, ok := h.server(int32(id))
	if !ok {
		reply(w, 2006, nil)
		code = 2006
		return
	}
	var result accounts.Login
	var pvid uint64
	if route == "/v2/account/RegisterGuest" {
		result, err = h.Service.Register(r.Context(), h.Config.AppCode)
	} else {
		pvid, err = strconv.ParseUint(r.PostForm.Get("pvid"), 10, 32)
		token := r.PostForm.Get("vs_token")
		if err != nil || pvid == 0 || len(token) == 0 || len(token) >= 255 {
			reply(w, 2, nil)
			return
		}
		result, err = h.Service.Authenticate(r.Context(), h.Config.AppCode, uint32(pvid), token)
	}
	if errors.Is(err, accounts.ErrCredentials) {
		code = 2005
		reply(w, code, map[string]any{"pvid": pvid, "otp": "", "server_url": ""})
		return
	}
	if err != nil {
		code = 14
		reply(w, code, nil)
		h.Log.Error("account_storage_failure", "route", route)
		return
	}
	code = 1
	confirmed := 0
	if h.Config.NicknameConfirmed {
		confirmed = 1
	}
	// These are the fields consumed by the native account parser. Empty optional
	// values are deliberate; this service does not invent a game inventory.
	data := map[string]any{"pvid": result.Account.PVID, "vs_token": result.VSToken, "otp": result.OTP,
		"nick_name": result.Account.Nickname, "nickname_confirm": confirmed, "email": "", "profile_url": "", "profile_status": "",
		"iap_quantity": 0, "action_benefit_quantity": 0, "iap_buy_cnt": []any{}, "begin_utc": result.Account.CreatedAt.Unix(),
		"new_res_ver": server.ResourceVersion, "country_code": "US", "srv_id": server.ID, "server_url": server.PublicURL,
		"login_day_count": 0, "web_token": "", "iv": "", "sns_list": map[string]string{"7": strconv.FormatUint(uint64(result.Account.PVID), 10)},
		"url_list": []any{}}
	reply(w, code, data)
}
func safeRequestID(value string) string {
	if len(value) != 32 {
		return ""
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return ""
		}
	}
	return value
}
