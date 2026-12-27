// SPDX-License-Identifier: GPL-3.0-only

// Package registry owns the server directory and its administrative policy.
// Discord identities are assertions from the trusted Natara service; PV, not
// the bot's command visibility, is the final authorization boundary.
package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Fault struct {
	Status        int
	Code, Message string
}

func (e *Fault) Error() string                    { return e.Message }
func fail(status int, code, message string) error { return &Fault{status, code, message} }

var ErrUnavailable = errors.New("registry unavailable")

const (
	PVOwner     = "pv_owner"
	ServerOwner = "server_owner"
)

type Text struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ResourceVersion uses a decimal string on the management API to avoid loss of
// uint64 precision in JavaScript/Discord bots. Client wire projection is numeric.
type Fields struct {
	SupportsExport      bool            `json:"supports_export"`
	SupportsReset       bool            `json:"supports_reset"`
	SupportsDeletion    bool            `json:"supports_deletion"`
	ChatURLs            ChatURLs        `json:"chat_urls,omitempty"`
	WebLinks            WebLinks        `json:"web_links,omitempty"`
	Languages           []string        `json:"languages"`
	Localizations       map[string]Text `json:"localizations"`
	PublicURL           string          `json:"public_url"`
	ResourceVersion     uint64          `json:"resource_version,string"`
	ResourceDownloadURL string          `json:"resource_download_url"`
	HealthCheckURL      string          `json:"health_check_url"`
}
type Patch struct {
	SupportsExport      *bool              `json:"supports_export,omitempty"`
	SupportsReset       *bool              `json:"supports_reset,omitempty"`
	SupportsDeletion    *bool              `json:"supports_deletion,omitempty"`
	ChatURLs            map[string]*string `json:"chat_urls,omitempty"`
	WebLinks            map[string]*string `json:"web_links,omitempty"`
	Languages           *[]string          `json:"languages,omitempty"`
	Localizations       *map[string]Text   `json:"localizations,omitempty"`
	PublicURL           *string            `json:"public_url,omitempty"`
	ResourceVersion     *uint64            `json:"resource_version,string,omitempty"`
	ResourceDownloadURL *string            `json:"resource_download_url,omitempty"`
	HealthCheckURL      *string            `json:"health_check_url,omitempty"`
}

func (p Patch) apply(f *Fields) {
	if p.SupportsReset != nil {
		f.SupportsReset = *p.SupportsReset
	}
	if p.SupportsExport != nil {
		f.SupportsExport = *p.SupportsExport
	}
	if p.SupportsDeletion != nil {
		f.SupportsDeletion = *p.SupportsDeletion
	}
	if p.ChatURLs != nil {
		urls := ChatURLs{}
		for k, v := range f.ChatURLs {
			urls[k] = v
		}
		for k, v := range p.ChatURLs {
			if v == nil {
				delete(urls, k)
			} else {
				urls[k] = *v
			}
		}
		f.ChatURLs = urls
	}
	if p.WebLinks != nil {
		links := WebLinks{}
		for key, value := range f.WebLinks {
			links[key] = value
		}
		f.WebLinks = links
		for key, value := range p.WebLinks {
			if value == nil {
				delete(f.WebLinks, key)
			} else {
				f.WebLinks[key] = *value
			}
		}
	}
	if p.Languages != nil {
		f.Languages = *p.Languages
	}
	if p.Localizations != nil {
		f.Localizations = *p.Localizations
	}
	if p.PublicURL != nil {
		f.PublicURL = *p.PublicURL
	}
	if p.ResourceVersion != nil {
		f.ResourceVersion = *p.ResourceVersion
	}
	if p.ResourceDownloadURL != nil {
		f.ResourceDownloadURL = *p.ResourceDownloadURL
	}
	if p.HealthCheckURL != nil {
		f.HealthCheckURL = *p.HealthCheckURL
	}
}

type Health struct {
	Status    string     `json:"status"`
	Incident  uint64     `json:"incident"`
	Failures  int        `json:"consecutive_failures"`
	Successes int        `json:"consecutive_successes"`
	CheckedAt *time.Time `json:"checked_at"`
	// Generation is persisted but removed from HTTP views. It prevents late
	// probe results from overwriting a changed URL or policy.
	Generation uint64 `json:"generation,omitempty"`
}
type ContactRecord struct {
	DiscordID string    `json:"discord_user_id"`
	At        time.Time `json:"at"`
}
type OperatorAgreement struct {
	URL     string `json:"url"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}
type AgreementAcceptance struct {
	OperatorAgreement
	Owner      string    `json:"owner_discord_id"`
	AcceptedAt time.Time `json:"accepted_at"`
}

type Server struct {
	AgreementAcceptance *AgreementAcceptance `json:"agreement_acceptance"`
	ID                  int32                `json:"id"`
	Owner               string               `json:"owner_discord_id"`
	Fields
	MaintenanceStartsAt   *time.Time      `json:"maintenance_starts_at"`
	SupportsPlatformManda bool            `json:"supports_platform_manda"`
	Crowded               bool            `json:"crowded"`
	New                   bool            `json:"new"`
	NewExpiresAt          *time.Time      `json:"new_expires_at"`
	Health                Health          `json:"health"`
	CreatedAt             time.Time       `json:"created_at"`
	UpdatedAt             time.Time       `json:"updated_at"`
	Disabled              bool            `json:"disabled"`
	ContactHistory        []ContactRecord `json:"contact_history"`
	Erased                bool            `json:"erased"`
}

// Preserve active maintenance from early unreleased registries that stored a
// boolean. Epoch means "already active; original start unknown". The next write
// stores only the timestamp; no independent maintenance flag remains.
func (s *Server) UnmarshalJSON(data []byte) error {
	// Before declarations existed, subscribed worlds received erasure work.
	// Preserve that behavior on old records only. New Fields default to false.
	s.SupportsDeletion = true
	type plain Server
	v := struct {
		*plain
		Legacy  *bool `json:"manual_maintenance"`
		Deleted *bool `json:"deleted"`
	}{plain: (*plain)(s)}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if s.Erased {
		s.SupportsPlatformManda = false
		s.SupportsDeletion = false
		s.SupportsExport = false
		s.SupportsReset = false
	}
	if v.Deleted != nil && *v.Deleted {
		s.Disabled = true
	}
	if s.MaintenanceStartsAt == nil && v.Legacy != nil && *v.Legacy {
		at := time.Unix(0, 0).UTC()
		s.MaintenanceStartsAt = &at
	}
	return nil
}
func (s Server) MaintenanceActive(now time.Time) bool {
	return s.MaintenanceStartsAt != nil && !now.Before(*s.MaintenanceStartsAt)
}

func (s Server) ClientState(now time.Time) int {
	if s.MaintenanceActive(now) || s.Health.Status != "healthy" {
		return 5
	}
	if s.Crowded {
		return 3
	}
	if s.New && (s.NewExpiresAt == nil || now.Before(*s.NewExpiresAt)) {
		return 2
	}
	return 1
}
func View(s Server, now time.Time) map[string]any {
	s.Health.Generation = 0
	if s.NewExpiresAt != nil && !now.Before(*s.NewExpiresAt) {
		s.New = false
	}
	return map[string]any{"server": s, "client_state": s.ClientState(now), "manual_maintenance_active": s.MaintenanceActive(now)}
}

type HealthPolicy struct {
	IntervalSeconds   int `json:"interval_seconds"`
	TimeoutSeconds    int `json:"timeout_seconds"`
	FailureThreshold  int `json:"failure_threshold"`
	RecoveryThreshold int `json:"recovery_threshold"`
}
type Settings struct {
	OperatorAgreement *OperatorAgreement `json:"operator_agreement"`
	LanguageOrder     []string           `json:"language_order"`
	ServerOrder       map[string][]int32 `json:"server_order"`
	Preferred         map[string]int32   `json:"preferred_servers"`
	Fallback          *int32             `json:"fallback_server_id"`
	DefaultNewTTL     *int64             `json:"default_new_ttl_seconds"`
	Health            HealthPolicy       `json:"health"`
}
type State struct {
	Revision         uint64            `json:"revision"`
	NextID           int64             `json:"next_id"`
	Roles            map[string]string `json:"roles"`
	Servers          map[int32]Server  `json:"servers"`
	Settings         Settings          `json:"settings"`
	VersionLocations map[string]string `json:"resource_version_locations"`
}

func initial(owners []string) (State, error) {
	s := State{Revision: 1, NextID: 1, Roles: map[string]string{}, Servers: map[int32]Server{}, VersionLocations: map[string]string{},
		Settings: Settings{LanguageOrder: []string{}, ServerOrder: map[string][]int32{}, Preferred: map[string]int32{}, Health: HealthPolicy{30, 5, 2, 2}}}
	for _, id := range owners {
		if !ValidDiscordID(id) {
			return s, fmt.Errorf("invalid bootstrap Discord ID")
		}
		s.Roles[id] = PVOwner
	}
	if len(s.Roles) == 0 {
		return s, errors.New("initial registry requires at least one bootstrap PV owner")
	}
	return s, nil
}
func ValidDiscordID(id string) bool {
	n, e := strconv.ParseUint(id, 10, 64)
	return e == nil && n > 0 && strconv.FormatUint(n, 10) == id
}
func Language(s string) bool { return slices.Contains([]string{"en", "ko", "ja", "zh", "zh-hant"}, s) }

// Keep probes and operator agreements HTTPS-only. The legacy game client
// needs direct HTTP endpoints for gameplay and resource downloads.
func validURL(value string) bool { return validRegistryURL(value, false) }

func validRegistryURL(value string, allowHTTP bool) bool {
	u, e := url.Parse(value)
	return e == nil && (u.Scheme == "https" || (allowHTTP && u.Scheme == "http")) && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Opaque == "" && len(value) <= 2048
}
func (f Fields) validate(policy *ProbePolicy) error {
	if err := f.ChatURLs.Validate(); err != nil {
		return err
	}
	if err := f.WebLinks.Validate(); err != nil {
		return err
	}
	if len(f.Languages) == 0 || len(f.Languages) > 5 || len(f.Localizations) > 5 {
		return fail(422, "invalid_server", "Specify supported languages and localizations")
	}
	seen := map[string]bool{}
	for _, lang := range f.Languages {
		if !Language(lang) || seen[lang] {
			return fail(422, "invalid_language", "Use unique native language codes")
		}
		seen[lang] = true
		t, ok := f.Localizations[lang]
		if !ok || strings.TrimSpace(t.Name) == "" || len(t.Name) > 120 || len(t.Description) > 1000 {
			return fail(422, "invalid_localization", "Each supported language needs a name and description")
		}
	}
	for lang, t := range f.Localizations {
		if !Language(lang) || strings.TrimSpace(t.Name) == "" || len(t.Name) > 120 || len(t.Description) > 1000 {
			return fail(422, "invalid_localization", "Invalid localized name or description")
		}
	}
	if !validRegistryURL(f.PublicURL, true) || !validRegistryURL(f.ResourceDownloadURL, true) || !validURL(f.HealthCheckURL) || f.ResourceVersion == 0 {
		return fail(422, "invalid_server", "Use HTTP or HTTPS for public_url and resource_download_url and HTTPS for health_check_url. Omit credentials, queries and fragments. Use a nonzero resource version")
	}
	if policy == nil || !policy.AllowsURL(f.HealthCheckURL) {
		return fail(422, "health_host_not_allowed", "The PV operator must allow this health-check host")
	}
	return nil
}
func validateSettings(st State, s Settings) error {
	if s.OperatorAgreement != nil && !s.OperatorAgreement.valid() {
		return fail(422, "invalid_operator_agreement", "Use an HTTPS URL, a version, and lowercase SHA-256")
	}
	if s.LanguageOrder == nil || s.ServerOrder == nil || s.Preferred == nil {
		return fail(422, "invalid_settings", "Language order and both mapping objects are required")
	}
	seen := map[string]bool{}
	for _, lang := range s.LanguageOrder {
		if !Language(lang) || seen[lang] {
			return fail(422, "invalid_language", "Invalid language order")
		}
		seen[lang] = true
	}
	for lang, ids := range s.ServerOrder {
		if !Language(lang) {
			return fail(422, "invalid_language", "Invalid ordering language")
		}
		used := map[int32]bool{}
		for _, id := range ids {
			v, ok := st.Servers[id]
			if !ok || v.Disabled || !slices.Contains(v.Languages, lang) || used[id] {
				return fail(422, "invalid_order", "Ordering must reference unique active servers supporting its language")
			}
			used[id] = true
		}
	}
	for lang, id := range s.Preferred {
		v, ok := st.Servers[id]
		if !Language(lang) || !ok || v.Disabled || !slices.Contains(v.Languages, lang) {
			return fail(422, "invalid_preference", "Preferred server must support its language")
		}
	}
	if s.Fallback != nil {
		v, ok := st.Servers[*s.Fallback]
		if !ok || v.Disabled {
			return fail(422, "invalid_fallback", "Fallback must reference an active server")
		}
	}
	if s.DefaultNewTTL != nil && (*s.DefaultNewTTL <= 0 || *s.DefaultNewTTL > 315360000) {
		return fail(422, "invalid_expiry", "Default New lifetime must be 1 second to 10 years, or null")
	}
	h := s.Health
	if h.IntervalSeconds < 1 || h.IntervalSeconds > 86400 || h.TimeoutSeconds < 1 || h.TimeoutSeconds > 300 || h.TimeoutSeconds > h.IntervalSeconds || h.FailureThreshold < 1 || h.FailureThreshold > 100 || h.RecoveryThreshold < 1 || h.RecoveryThreshold > 100 {
		return fail(422, "invalid_health_policy", "Invalid health-check interval, timeout or thresholds")
	}
	return nil
}
