// SPDX-License-Identifier: GPL-3.0-only
// Package discovery publishes platform entry points and the current server list.
// Game resource requirements belong to login, never to discovery.
package discovery

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/observability"
	"blustone-platformv/internal/registry"
	"blustone-platformv/internal/webpages"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
)

type URL struct {
	Key        string `json:"url_key"`
	Address    string `json:"address"`
	Parameters string `json:"param_format"`
}
type Config struct {
	PVURL       string `json:"pv_url"`
	Country     string `json:"country_code"`
	Maintenance bool   `json:"maintenance"`
	URLs        []URL  `json:"url_list"`
}

func validURL(s string) bool {
	u, e := url.Parse(s)
	return e == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && u.Fragment == "" && len(s) <= 2048
}
func (c Config) Validate() error {
	if !validURL(c.PVURL) || len(c.Country) != 2 {
		return errors.New("invalid discovery settings")
	}
	seen := map[string]bool{}
	for _, u := range c.URLs {
		if slices.Contains(registry.ChatKeys(), u.Key) {
			return errors.New("configure chat URLs on each world, not discovery")
		}
		if u.Key == "" || seen[u.Key] || !validURL(u.Address) || len(u.Parameters) > 2048 {
			return errors.New("invalid discovery URL")
		}
		seen[u.Key] = true
	}
	if !seen["maintenance"] {
		return errors.New("maintenance URL required")
	}
	return nil
}

// Load bounds the file and rejects unknown keys/extra JSON. Reloading lets an
// operator switch maintenance without restarting the account service.
func Load(path string) (Config, error) {
	var c Config
	f, e := os.Open(path)
	if e != nil {
		return c, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if e != nil || len(b) > 64<<10 {
		return c, errors.New("discovery file too large")
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if e = d.Decode(&c); e != nil {
		return c, e
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return c, errors.New("extra discovery JSON")
	}
	return c, c.Validate()
}

type Handler struct {
	Games   accounts.Service
	AppCode string
	Config  func() (Config, error)
	Catalog func(context.Context, string) (registry.Catalog, error)
	Log     *slog.Logger
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	code := 2
	var revision string
	defer func() {
		observability.Result(r.Context(), code)
		if revision != "" {
			h.Log.Info("discovery_request", "result_code", code, "res_ver", revision)
			return
		}
		h.Log.Info("discovery_request", "result_code", code)
	}()
	send := func(result int, data any) {
		code = result
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"result_code": result, "ret_data": data})
	}
	bad := func() { send(2, map[string]any{}) }
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || media != "application/x-www-form-urlencoded" || r.URL.RawQuery != "" {
		bad()
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if r.ParseForm() != nil {
		bad()
		return
	}
	for _, v := range r.PostForm {
		if len(v) != 1 || strings.ContainsRune(v[0], 0) {
			bad()
			return
		}
	}
	app := r.PostForm.Get("app_code")
	if app != h.AppCode && !h.Games.AllowsApp(app) {
		bad()
		return
	}
	// Parse directly into uint64: never pass resource versions through float64,
	// compare them to a world's version, or replace them with a configured value.
	versionText := r.PostForm.Get("res_ver")
	if versionText == "" || strings.IndexFunc(versionText, func(c rune) bool { return c < '0' || c > '9' }) >= 0 {
		bad()
		return
	}
	version, e := strconv.ParseUint(versionText, 10, 64)
	if e != nil {
		bad()
		return
	}
	lang := r.PostForm.Get("lang")
	if lang == "" {
		lang = "en"
	}
	if !registry.Language(lang) {
		bad()
		return
	}
	// Count validated forms, including maintenance and version zero.
	// Keep uint64 precision through JSON and Loki. Never attach the raw form.
	if r.Header.Get("X-Blustone-Discovery-Probe") != "1" {
		revision = strconv.FormatUint(version, 10)
	}
	cfg, e := h.Config()
	if e != nil {
		send(14, map[string]any{})
		return
	}
	catalog := registry.Catalog{Rows: []registry.CatalogRow{}, Names: []registry.CatalogName{}, Options: []registry.Option{}}
	if !cfg.Maintenance {
		catalog, e = h.Catalog(r.Context(), lang)
		if e != nil {
			send(14, map[string]any{})
			return
		}
	}
	if len(h.Games.GameApps) > 0 {
		catalog = catalog.FilterWorlds(func(id int32) bool { return h.Games.WorldApp(id) == app })
	}
	// An empty directory is maintenance rather than an unusable online launcher.
	maintenance := cfg.Maintenance || len(catalog.Rows) == 0
	result, state := 1, 2
	if maintenance {
		result, state = 1002, 1
	}
	// Copy before localizing: configuration may be shared across concurrent requests.
	urls := append([]URL(nil), cfg.URLs...)
	for i := range urls {
		urls[i].Address = webpages.Address(urls[i].Address, lang)
	}
	data := map[string]any{"pv_url": cfg.PVURL, "res_ver": version, "country_code": cfg.Country,
		"auto_login": 1, "forced_update": 0, "state": state, "sns_list": []int{0}, "hash_tag": []any{},
		"url_list": urls, "app_srv_list": catalog.Rows, "app_srv_name_list": catalog.Names, "client_option": catalog.Options}
	send(result, data)
}
