// SPDX-License-Identifier: GPL-3.0-only
package discovery

import (
	"blustone-platformv/internal/webpages"
	"encoding/json"
	"net/http"
	"net/url"
)

// LinkHandler resolves the same operator-controlled links as GetBaseInfo.
// The registry handler authenticates the calling service before delegating here.
// It never fetches page content or substitutes a bundled page for an operator's.
type LinkHandler struct {
	Config func() (Config, error)
}

func (h LinkHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	reply := func(status int, value any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
	problem := func(status int, code, message string) {
		reply(status, map[string]any{"error": map[string]string{"code": code, "message": message}})
	}
	var key string
	unavailableCode, unavailableMessage := "policy_unavailable", "Policy link is not configured or temporarily unavailable"
	switch r.URL.Path {
	case "/internal/natara/v1/policies/terms":
		key = "rules_service"
	case "/internal/natara/v1/policies/privacy":
		key = "rules_privacy"
	case "/internal/natara/v1/account/login-url":
		key = "email_login"
		unavailableCode, unavailableMessage = "login_url_unavailable", "Account sign-in link is not configured or temporarily unavailable"
	default:
		problem(404, "not_found", "Unknown page-link route")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		problem(405, "method_not_allowed", "Use GET")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["language"]) > 1 || len(query.Get("language")) > 32 {
		problem(400, "invalid_query", "Specify language at most once")
		return
	}
	for name := range query {
		if name != "language" {
			problem(400, "invalid_query", "Only the language query parameter is accepted")
			return
		}
	}
	unavailable := func() { problem(503, unavailableCode, unavailableMessage) }
	if h.Config == nil {
		unavailable()
		return
	}
	cfg, err := h.Config()
	if err != nil || cfg.Validate() != nil {
		unavailable()
		return
	}
	language := webpages.Locale(query.Get("language"))
	for _, entry := range cfg.URLs {
		if entry.Key != key {
			continue
		}
		address := webpages.Address(entry.Address, language)
		// Policies cannot require parameter formatting. The sign-in page is a
		// standalone browser entry point: native-only app/market/lang formatting
		// is deliberately not appended, and no account ticket is minted here.
		if (key != "email_login" && entry.Parameters != "") || !validURL(address) {
			unavailable()
			return
		}
		reply(200, map[string]any{"data": map[string]string{"url": address, "language": language}})
		return
	}
	unavailable()
}
