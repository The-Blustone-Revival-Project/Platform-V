// SPDX-License-Identifier: GPL-3.0-only

// Package httpapi implements the private, logical account backend consumed by
// transport. It does not perform PV encryption or provide service discovery.
package httpapi

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/mailbox"
	"blustone-platformv/internal/nicknames"
	"blustone-platformv/internal/observability"
	"blustone-platformv/internal/pushoptions"
	"blustone-platformv/internal/region"
	"blustone-platformv/internal/registry"
	"blustone-platformv/internal/storage"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type Server struct {
	ChatURLs            registry.ChatURLs `json:"chat_urls,omitempty"`
	WebLinks            registry.WebLinks `json:"web_links,omitempty"`
	ID                  int32             `json:"id"`
	Name                string            `json:"name,omitempty"`
	Description         string            `json:"description,omitempty"`
	PublicURL           string            `json:"public_url"`
	ResourceVersion     uint64            `json:"resource_version"`
	ResourceDownloadURL string            `json:"resource_download_url,omitempty"`
}
type Config struct {
	TransportIdentities []string         `json:"transport_identities"`
	GameApps            map[int32]string `json:"game_apps,omitempty"`
	AppCode             string           `json:"app_code"`
	DefaultProfileURL   string           `json:"-"`
	Servers             []Server         `json:"servers"`
}

func (c Config) Validate() error { return c.validate(false) }

// ValidateRegistry permits an initially empty directory. Registry mode never
// routes accounts through startup-file rows; discovery reports maintenance.
func (c Config) ValidateRegistry() error { return c.validate(true) }

func (c Config) validate(registry bool) error {
	if c.AppCode == "" || (!registry && len(c.Servers) == 0) {
		return errors.New("app code and servers required")
	}
	for id, app := range c.GameApps {
		if id <= 0 || app == "" || len(app) > 64 || strings.TrimSpace(app) != app || strings.ContainsRune(app, 0) {
			return errors.New("invalid game_apps mapping")
		}
	}
	if len(c.TransportIdentities) == 0 {
		return errors.New("transport_identities required")
	}
	for _, name := range c.TransportIdentities {
		u, e := url.Parse(name)
		if e != nil || u.Scheme != "spiffe" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("invalid transport identity")
		}
	}
	seen := map[int32]bool{}
	for _, s := range c.Servers {
		if err := s.ChatURLs.Validate(); err != nil {
			return err
		}
		if err := s.WebLinks.Validate(); err != nil {
			return err
		}
		u, err := url.Parse(s.PublicURL)
		if s.ID <= 0 || seen[s.ID] || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("invalid server configuration")
		}
		seen[s.ID] = true
	}
	return nil
}

type Handler struct {
	EstimateZone func(netip.Addr) string
	Mail         *mailbox.Service
	GameOptions  func(context.Context, uint32, string, []pushoptions.Option, bool) ([]pushoptions.Option, error)
	// PVSupportURL reloads the platform customer_service destination. Missing
	// configuration falls back to the existing localized PV support page.
	PVSupportURL func(context.Context) (string, error)
	Service      accounts.Service
	Config       Config
	Log          *slog.Logger
	// When enabled, the durable registry replaces startup-file server routing.
	ColdWorld    func(context.Context, uint32, string) (int32, error)
	ServerLookup func(context.Context, int32) (Server, bool, error)
	ProfileURL   func(context.Context, uint32) (string, error)
	LoginDenied  func(context.Context, int32, uint32, string) error
	WebOrigin    string
	SNSList      func(context.Context, uint32) (map[string]string, error)
	// DeviceObservation intentionally receives no account identity or credentials.
	DeviceObservation func(context.Context, string, string) error
	Nicknames         *nicknames.Policy
	ConfirmName       func(context.Context, string, uint32, string, string, *nicknames.Policy, time.Time) (string, error)
	NameConfirmed     func(context.Context, uint32) (bool, error)
}

func (h Handler) server(ctx context.Context, id int32) (Server, bool, error) {
	if h.ServerLookup != nil {
		return h.ServerLookup(ctx, id)
	}
	for _, s := range h.Config.Servers {
		if s.ID == id {
			return s, true, nil
		}
	}
	return Server{}, false, nil
}
func reply(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"result_code": code, "ret_data": data})
}

// The stock client can leave auto-login for the sign-in screen on 2028.
// Code 3 instead displays local error 2005 and exits with the saved login intact.
const invalidSavedLogin = 2028

// invalidClientOTP cannot be issued by secret(), whose output is standard Base64.
// A nonempty value replaces stale client state if a callback parses denial data.
const invalidClientOTP = "PV-FROZEN-NO-OTP"

func accountFailureData(pvid uint64) map[string]any {
	if pvid == 0 {
		// Registration has no account yet. Do not fabricate an identity: code 3
		// is classified before the recovered registration callback parses data.
		return map[string]any{}
	}
	return map[string]any{"pvid": pvid, "otp": invalidClientOTP, "server_url": "", "url_list": []any{}}
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/message/") && h.Mail != nil {
		h.mail(w, r)
		return
	}
	if r.URL.Path == "/push/GetOption" || r.URL.Path == "/push/SetOption" {
		h.gameOptions(w, r)
		return
	}
	// Compatibility only. Transport verifies/decrypts the protected request; PV
	// deliberately does not read, parse, log, aggregate or persist its AP payload.
	// Keep this before account parsing, observation hooks and account request logs.
	if r.URL.Path == "/pv_tracker/MarkAP" {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		observability.Result(r.Context(), 1)
		reply(w, 1, map[string]any{})
		return
	}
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
		observability.Result(r.Context(), code)
		h.Log.Info("account_request", "route", route, "request_id", safeRequestID(r.Header.Get("X-Request-ID")), "result_code", code, "duration_ms", time.Since(start).Milliseconds())
	}()
	if r.URL.Path != "/v2/account/RegisterGuest" && r.URL.Path != "/v2/account/Login" && r.URL.Path != "/account/ConfirmNickname" {
		w.WriteHeader(404)
		return
	}
	route = r.URL.Path
	var pvid uint64
	fail := func(resultCode int) {
		code = resultCode
		reply(w, code, accountFailureData(pvid))
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	mediaType, _, mediaErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if r.URL.RawQuery != "" || mediaErr != nil || mediaType != "application/x-www-form-urlencoded" {
		fail(2)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if r.ParseForm() != nil {
		fail(2)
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
			fail(2)
			return
		}
	}
	app := r.PostForm.Get("app_code")
	if (app != h.Config.AppCode && !h.Service.AllowsApp(app)) || r.PostForm.Get("app_ver") == "" || r.PostForm.Get("platform") != "1" {
		fail(2)
		return
	}
	if route == "/account/ConfirmNickname" {
		id, e := strconv.ParseUint(r.PostForm.Get("pvid"), 10, 32)
		if e != nil || id == 0 || r.PostForm.Get("otp") == "" || len(r.PostForm.Get("otp")) > 255 {
			fail(3)
			return
		}
		if h.ConfirmName == nil || h.Nicknames == nil {
			fail(14)
			return
		}
		name, e := h.ConfirmName(r.Context(), app, uint32(id), r.PostForm.Get("otp"), r.PostForm.Get("nick_name"), h.Nicknames, time.Now().UTC())
		if e != nil {
			switch {
			case errors.Is(e, accounts.ErrCredentials), errors.Is(e, accounts.ErrFrozen):
				code = 3
			case errors.Is(e, nicknames.ErrTaken), errors.Is(e, nicknames.ErrReserved):
				code = 2017
			case errors.Is(e, nicknames.ErrConfirmed):
				code = 2027
			case errors.Is(e, nicknames.ErrLength):
				// The stock popup has a too-long toast but no too-short toast.
				code = 2012
				if utf8.RuneCountInString(r.PostForm.Get("nick_name")) < nicknames.MinLength {
					code = 2011
				}
			case errors.Is(e, nicknames.ErrSpace):
				code = 2025
			case errors.Is(e, nicknames.ErrInvalid):
				code = 2026
			case errors.Is(e, nicknames.ErrBlocked):
				code = 2011
			default:
				code = 14
			}
			reply(w, code, map[string]any{})
			return
		}
		code = 1
		reply(w, code, map[string]string{"nick_name": name})
		return
	}
	// Only echo an unambiguous uint32 identity. No OTP is issued before admission.
	if route == "/v2/account/Login" {
		var parseErr error
		pvid, parseErr = strconv.ParseUint(r.PostForm.Get("pvid"), 10, 32)
		token := r.PostForm.Get("vs_token")
		if parseErr != nil || pvid == 0 || len(token) == 0 || len(token) >= 255 {
			pvid = 0
			fail(2)
			return
		}
	}
	id, err := strconv.ParseInt(r.PostForm.Get("srv_id"), 10, 32)
	if err != nil {
		fail(2)
		return
	}
	if route == "/v2/account/Login" && r.PostForm.Get("srv_id") == "0" && h.ColdWorld != nil {
		// Verify before consulting private preferences or visit history. Authenticate
		// rechecks credentials after admission and remains the only OTP issuer here.
		if _, e := h.Service.VerifyCredential(r.Context(), app, uint32(pvid), r.PostForm.Get("vs_token")); e != nil {
			if errors.Is(e, accounts.ErrNotFound) || errors.Is(e, accounts.ErrCredentials) {
				fail(invalidSavedLogin)
			} else {
				fail(14)
			}
			return
		}
		chosen, e := h.ColdWorld(accounts.WithApp(r.Context(), app), uint32(pvid), r.PostForm.Get("lang"))
		if e != nil {
			fail(14)
			return
		}
		if chosen <= 0 {
			fail(3)
			return
		}
		id = int64(chosen)
	}
	if expected := h.Service.WorldApp(int32(id)); expected != "" && expected != app {
		fail(3)
		return
	}
	server, ok, lookupErr := h.server(r.Context(), int32(id))
	if lookupErr != nil {
		code = 14
		fail(code)
		h.Log.Error("registry_lookup_failure")
		return
	}
	if !ok {
		if h.LoginDenied != nil && pvid != 0 {
			if e := h.LoginDenied(r.Context(), int32(id), uint32(pvid), r.PostForm.Get("vs_token")); e != nil {
				h.Log.Error("notification_enqueue_failed")
			}
		}
		fail(3)
		return
	}
	worldLinks, linkErr := h.worldWebLinks(r.Context(), server.WebLinks, server.ChatURLs, r.PostForm.Get("lang"))
	if linkErr != nil {
		fail(14)
		return
	}
	ctx, bindErr := loginContext(r, int32(id), h.Config.TransportIdentities)
	if bindErr != nil {
		fail(3)
		return
	}
	// A fresh guest starts at zero. Check returning credentials before exposing
	// an ID to a world and before replacing an existing OTP.
	var free uint32
	if route == "/v2/account/Login" && h.Mail != nil && h.Mail.HasSummary(server.ID) {
		if e := h.Service.ValidateLogin(ctx, app, uint32(pvid), r.PostForm.Get("vs_token")); e != nil {
			if errors.Is(e, accounts.ErrInvalidVSToken) {
				fail(invalidSavedLogin)
			} else if errors.Is(e, accounts.ErrCredentials) || errors.Is(e, accounts.ErrFrozen) {
				fail(3)
			} else {
				fail(14)
			}
			return
		}
		summary, e := h.Mail.Summary(ctx, server.ID, uint32(pvid))
		if e != nil {
			fail(14)
			return
		}
		free = summary.Free
	}
	// Only loginContext's pinned mTLS identity can supply this private hint.
	// Resolve lazily inside the login transaction after credential checks.
	hints := &region.Login{}
	if values := r.Header.Values("X-Blustone-Client-IP"); h.EstimateZone != nil && len(values) == 1 {
		if addr, e := netip.ParseAddr(values[0]); e == nil && addr.Zone() == "" && addr.Unmap().IsGlobalUnicast() && !addr.Unmap().IsPrivate() {
			hints.Estimate = func() string { return h.EstimateZone(addr.Unmap()) }
		}
	}
	ctx = region.WithLogin(ctx, hints)
	if lang := r.PostForm.Get("lang"); registry.Language(lang) {
		ctx = storage.WithChatLanguage(ctx, lang)
	}
	var result accounts.Login
	if route == "/v2/account/RegisterGuest" {
		result, err = h.Service.Register(ctx, app)
		if err == nil {
			observability.AccountCreated(ctx)
		}
	} else {
		token := r.PostForm.Get("vs_token")
		result, err = h.Service.Authenticate(ctx, app, uint32(pvid), token)
	}
	if errors.Is(err, accounts.ErrInvalidVSToken) {
		fail(invalidSavedLogin)
		return
	}
	if errors.Is(err, accounts.ErrFrozen) {
		fail(3)
		return
	}
	if errors.Is(err, accounts.ErrCredentials) {
		fail(3)
		return
	}
	if err != nil {
		code = 14
		fail(code)
		h.Log.Error("account_storage_failure", "route", route)
		return
	}
	pvid = uint64(result.Account.PVID)
	profile := h.Config.DefaultProfileURL
	if h.ProfileURL != nil {
		profile, err = h.ProfileURL(r.Context(), result.Account.PVID)
		if err != nil {
			code = 14
			fail(code)
			return
		}
	}
	if profile == "" {
		profile = h.Config.DefaultProfileURL
	}
	code = 1
	confirmed := 0
	if h.NameConfirmed != nil {
		named, e := h.NameConfirmed(r.Context(), result.Account.PVID)
		if e != nil {
			fail(14)
			return
		}
		if named {
			confirmed = 1
		}
	}
	// These are the fields consumed by the native account parser. Empty optional
	// values are deliberate; this service does not invent a game inventory.
	data := map[string]any{"pvid": result.Account.PVID, "vs_token": result.VSToken, "otp": result.OTP,
		"nick_name": result.Account.Nickname, "nickname_confirm": confirmed, "email": "", "profile_url": profile, "profile_status": "",
		"iap_quantity": 0, "action_benefit_quantity": free, "iap_buy_cnt": []any{}, "begin_utc": result.Account.CreatedAt.Unix(),
		"new_res_ver": server.ResourceVersion, "country_code": hints.Country, "srv_id": server.ID, "server_url": server.PublicURL,
		"login_day_count": 0, "web_token": "", "iv": "", "sns_list": map[string]string{"7": strconv.FormatUint(uint64(result.Account.PVID), 10)},
		"url_list": worldLinks}
	if server.ResourceDownloadURL != "" {
		data["url_list"] = append(data["url_list"].([]any), map[string]string{"url_key": "cdn", "address": server.ResourceDownloadURL, "param_format": ""})
	}
	if h.WebOrigin != "" {
		urls := data["url_list"].([]any)
		urls = append(urls, map[string]string{"url_key": "email_login", "address": h.WebOrigin + "/web/login", "param_format": "?app_code=%s&market=%d&lang=%s"}, map[string]string{"url_key": "my_info", "address": h.WebOrigin + "/web/account", "param_format": "?web_token=%s&sns=%s&lang=%s"})
		data["url_list"] = urls
	}
	if h.SNSList != nil {
		sns, e := h.SNSList(r.Context(), result.Account.PVID)
		if e != nil {
			fail(14)
			return
		}
		data["sns_list"] = sns
	}
	if h.DeviceObservation != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 200*time.Millisecond)
		err := h.DeviceObservation(ctx, r.PostForm.Get("device_id"), r.PostForm.Get("extra_data"))
		cancel()
		if err != nil {
			h.Log.Warn("device_analytics_collection_failed")
		}
	}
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
