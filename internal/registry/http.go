// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Identities maps certificate URI SANs to manage/catalog scopes. Certificate
// chain verification alone is insufficient: an adapter cert is not Natara.
type Identities map[string][]string

func (ids Identities) scope(state *tls.ConnectionState, wanted string) bool {
	if state == nil || len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
		return false
	}
	for _, uri := range state.PeerCertificates[0].URIs {
		for _, scope := range ids[uri.String()] {
			if scope == wanted {
				return true
			}
		}
	}
	return false
}

type Handler struct {
	Service             *Service
	Identities          Identities
	Log                 *slog.Logger
	Players             http.Handler
	Validation          http.Handler
	Notifications       http.Handler
	ServiceMessages     http.Handler
	ServiceMessageAdmin http.Handler
	Links               http.Handler
}
type actorKey struct{}

func actor(r *http.Request) string { return r.Context().Value(actorKey{}).(string) }
func send(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func problem(w http.ResponseWriter, e error) {
	var f *Fault
	if !errors.As(e, &f) {
		f = &Fault{503, "service_unavailable", "Registry temporarily unavailable"}
	}
	send(w, f.Status, map[string]any{"error": map[string]string{"code": f.Code, "message": f.Message}})
}
func etag(revision uint64) string { return fmt.Sprintf("\"%d\"", revision) }
func readRevision(r *http.Request) (uint64, error) {
	v := r.Header.Get("If-Match")
	if v == "" {
		return 0, fail(428, "precondition_required", "Send the ETag revision in If-Match")
	}
	if len(r.Header.Values("If-Match")) != 1 {
		return 0, fail(400, "invalid_revision", "Send exactly one If-Match header")
	}
	if len(v) < 3 || v[0] != '"' || v[len(v)-1] != '"' {
		return 0, fail(400, "invalid_revision", "If-Match must be a quoted numeric revision")
	}
	n, e := strconv.ParseUint(v[1:len(v)-1], 10, 64)
	if e != nil || n == 0 {
		return 0, fail(400, "invalid_revision", "Invalid If-Match revision")
	}
	return n, nil
}
func validKey(key string) bool {
	if len(key) < 1 || len(key) > 128 {
		return false
	}
	for _, c := range key {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
func decode(body []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return fail(400, "invalid_json", "Invalid JSON, field type or unknown field")
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return fail(400, "invalid_json", "Expected exactly one JSON object")
	}
	return nil
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/internal/services/v1/messages/") && h.ServiceMessages != nil {
		h.ServiceMessages.ServeHTTP(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/internal/natara/v1/notifications/") && h.Notifications != nil {
		h.Notifications.ServeHTTP(w, r)
		return
	}
	if (r.URL.Path == "/internal/accounts/v1/world-ready" || r.URL.Path == "/internal/accounts/v1/world-context" || r.URL.Path == "/internal/accounts/v1/mail" || r.URL.Path == "/internal/platform/v1/mail" || r.URL.Path == "/internal/accounts/v1/validate" || r.URL.Path == "/internal/accounts/v1/notifications") && h.Validation != nil {
		h.Validation.ServeHTTP(w, r)
		return
	}
	manage := h.Identities.scope(r.TLS, "manage")
	catalog := h.Identities.scope(r.TLS, "catalog")
	if !manage && !catalog {
		problem(w, fail(403, "untrusted_service", "A permitted mTLS service identity is required"))
		return
	}
	if r.URL.Path == "/internal/natara/v1/operator-agreement" {
		if r.Method != "GET" {
			problem(w, fail(405, "method_not_allowed", "Use GET"))
			return
		}
		if r.URL.RawQuery != "" {
			problem(w, fail(400, "invalid_query", "Queries are not accepted"))
			return
		}
		st, err := h.Service.Repo.Read(r.Context())
		if err != nil {
			problem(w, err)
			return
		}
		if st.Settings.OperatorAgreement == nil || !st.Settings.OperatorAgreement.valid() {
			problem(w, fail(503, "operator_agreement_unavailable", "Operator agreement is not configured"))
			return
		}
		w.Header().Set("ETag", etag(st.Revision))
		send(w, 200, map[string]any{"data": st.Settings.OperatorAgreement, "revision": st.Revision})
		return
	}
	// Public page links are non-personal reads, like catalog. No Discord actor or
	// platform role is needed, but a permitted mTLS service is still required.
	if r.URL.Path == "/internal/natara/v1/policies/terms" || r.URL.Path == "/internal/natara/v1/policies/privacy" || r.URL.Path == "/internal/natara/v1/account/login-url" {
		if h.Links == nil {
			code := "policy_unavailable"
			if r.URL.Path == "/internal/natara/v1/account/login-url" {
				code = "login_url_unavailable"
			}
			problem(w, fail(503, code, "Page links are not configured"))
			return
		}
		h.Links.ServeHTTP(w, r)
		return
	}
	if r.URL.Path == "/internal/natara/v1/catalog" && r.Method == "GET" {
		for key := range r.URL.Query() {
			if key != "language" {
				problem(w, fail(400, "invalid_query", "Only the language query parameter is accepted"))
				return
			}
		}
		if r.URL.Query().Has("language") && len(r.URL.Query()["language"]) != 1 {
			problem(w, fail(400, "invalid_language", "Specify language once"))
			return
		}
		c, rev, e := h.Service.Catalog(r.Context(), r.URL.Query().Get("language"))
		if e != nil {
			problem(w, e)
			return
		}
		w.Header().Set("ETag", etag(rev))
		send(w, 200, map[string]any{"data": c, "revision": rev})
		return
	}
	if !manage {
		problem(w, fail(403, "forbidden", "Service has no management scope"))
		return
	}
	id := r.Header.Get("X-Discord-User-ID")
	if len(r.Header.Values("X-Discord-User-ID")) != 1 || !ValidDiscordID(id) {
		problem(w, fail(400, "invalid_actor", "Send exactly one canonical Discord user ID"))
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), actorKey{}, id))
	if strings.HasPrefix(r.URL.Path, "/internal/natara/v1/service-messages/") && h.ServiceMessageAdmin != nil {
		h.ServiceMessageAdmin.ServeHTTP(w, r)
		return
	}
	if h.Players != nil && strings.HasPrefix(r.URL.Path, "/internal/natara/v1/players/") {
		h.Players.ServeHTTP(w, r)
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, fail(400, "invalid_query", "Queries are not accepted on management routes"))
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/internal/natara/v1/")
	if path == r.URL.Path {
		problem(w, fail(404, "not_found", "Unknown management route"))
		return
	}
	if r.Method != "GET" && h.Service.OwnerAvailable != nil {
		allowed, err := h.Service.OwnerAvailable(r.Context(), id)
		if err != nil {
			problem(w, err)
			return
		}
		if !allowed {
			problem(w, fail(409, "account_deletion_pending", "Wait for account deletion to finish"))
			return
		}
	}
	if r.Method == "GET" {
		h.get(w, r, path)
		return
	}
	if r.Method != "POST" && r.Method != "PUT" && r.Method != "PATCH" && r.Method != "DELETE" {
		problem(w, fail(405, "method_not_allowed", "Unsupported method"))
		return
	}
	rev, e := readRevision(r)
	if e != nil {
		problem(w, e)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(r.Header.Values("Idempotency-Key")) != 1 || !validKey(key) {
		problem(w, fail(400, "invalid_idempotency_key", "Send one 1-128 character alphanumeric, hyphen or underscore key"))
		return
	}
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || media != "application/json" {
		problem(w, fail(415, "unsupported_media_type", "Use application/json"))
		return
	}
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 128<<10))
	if e != nil {
		problem(w, fail(413, "request_too_large", "Request exceeds 128 KiB"))
		return
	}
	c := Command{Actor: id, Key: key, Expected: rev, Fingerprint: Fingerprint(r.Method, r.URL.Path, body), Now: h.Service.now()}
	result, e := h.mutate(r, path, body, &c)
	if e != nil {
		var fault *Fault
		if !errors.As(e, &fault) {
			h.Log.Error("registry_store_failure", "action", c.Action)
		}
		problem(w, e)
		return
	}
	w.Header().Set("ETag", etag(result.Revision))
	if result.Replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	if c.Action == "server.create" {
		var created struct {
			Server Server `json:"server"`
		}
		if json.Unmarshal(result.Data, &created) == nil {
			c.Target = target(created.Server.ID)
		}
	}
	h.Log.Info("registry_change", "action", c.Action, "revision", result.Revision, "replayed", result.Replayed)
	send(w, 200, result)
}

func (h Handler) get(w http.ResponseWriter, r *http.Request, path string) {
	st, e := h.Service.Repo.Read(r.Context())
	if e != nil {
		problem(w, e)
		return
	}
	id := actor(r)
	role := st.Roles[id]
	if role == "" {
		role = "none"
	}
	var data any
	switch {
	case path == "me":
		data = map[string]any{"discord_user_id": id, "role": role, "can_register_servers": role == PVOwner || role == ServerOwner, "can_manage_platform": role == PVOwner}
	case path == "settings":
		if e = pv(&st, id); e != nil {
			problem(w, e)
			return
		}
		data = st.Settings
	case path == "principals":
		if e = pv(&st, id); e != nil {
			problem(w, e)
			return
		}
		data = st.Roles
	case path == "servers":
		if role == "none" {
			problem(w, fail(403, "forbidden", "Administrative role required"))
			return
		}
		rows := []any{}
		ids := make([]int32, 0, len(st.Servers))
		for serverID := range st.Servers {
			ids = append(ids, serverID)
		}
		sortIDs(ids)
		for _, serverID := range ids {
			v := st.Servers[serverID]
			if role == PVOwner || v.Owner == id {
				rows = append(rows, agreementView(st, v, h.Service.now()))
			}
		}
		data = rows
	case strings.HasPrefix(path, "servers/"):
		n, e := parseID(strings.TrimPrefix(path, "servers/"))
		if e != nil {
			problem(w, e)
			return
		}
		v, e := owned(&st, id, n)
		if e != nil {
			problem(w, e)
			return
		}
		data = agreementView(st, v, h.Service.now())
	default:
		problem(w, fail(404, "not_found", "Unknown management route"))
		return
	}
	w.Header().Set("ETag", etag(st.Revision))
	send(w, 200, map[string]any{"data": data, "revision": st.Revision})
}
func parseID(s string) (int32, error) {
	n, e := strconv.ParseInt(s, 10, 32)
	if e != nil || n <= 0 || strconv.FormatInt(n, 10) != s {
		return 0, fail(404, "not_found", "Invalid server ID")
	}
	return int32(n), nil
}

func (h Handler) mutate(r *http.Request, path string, body []byte, c *Command) (Reply, error) {
	empty := Reply{}
	// Reject duplicate JSON property names before decoding typed requests. They
	// are ambiguous across bot clients and must not alter permissions silently.
	if e := uniqueJSON(body); e != nil {
		return empty, fail(400, "invalid_json", "Expected one valid JSON object with unique property names")
	}
	if strings.HasSuffix(path, "/disabled") && r.Method == "PUT" {
		id, e := parseID(strings.TrimSuffix(strings.TrimPrefix(path, "servers/"), "/disabled"))
		if e != nil {
			return empty, e
		}
		var v struct {
			Disabled *bool `json:"disabled"`
		}
		if e = decode(body, &v); e != nil {
			return empty, e
		}
		if v.Disabled == nil {
			return empty, fail(422, "invalid_disabled", "Send disabled boolean")
		}
		c.Action = "server.disable"
		c.Target = target(id)
		return h.Service.SetDisabled(r.Context(), *c, id, *v.Disabled)
	}
	switch {
	case path == "servers" && r.Method == "POST":
		var f Fields
		if e := decode(body, &f); e != nil {
			return empty, e
		}
		c.Action = "server.create"
		return h.Service.Create(r.Context(), *c, f)
	case path == "settings" && r.Method == "PUT":
		var s Settings
		if e := decode(body, &s); e != nil {
			return empty, e
		}
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(body, &fields)
		for _, name := range []string{"operator_agreement", "language_order", "server_order", "preferred_servers", "fallback_server_id", "default_new_ttl_seconds", "health"} {
			if _, ok := fields[name]; !ok {
				return empty, fail(422, "invalid_settings", "Send the full settings object, including explicit null fields")
			}
		}
		c.Action = "settings.update"
		return h.Service.Configure(r.Context(), *c, s)
	case strings.HasPrefix(path, "principals/") && r.Method == "PUT":
		id := strings.TrimPrefix(path, "principals/")
		var v struct {
			Role string `json:"role"`
		}
		if e := decode(body, &v); e != nil {
			return empty, e
		}
		c.Action = "principal.role"
		c.Target = id
		return h.Service.Role(r.Context(), *c, id, v.Role)
	case strings.HasPrefix(path, "servers/"):
		parts := strings.Split(strings.TrimPrefix(path, "servers/"), "/")
		id, e := parseID(parts[0])
		if e != nil {
			return empty, e
		}
		c.Target = target(id)
		if len(parts) == 1 && r.Method == "PATCH" {
			var p Patch
			if e := decode(body, &p); e != nil {
				return empty, e
			}
			if bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
				return empty, fail(400, "invalid_json", "Expected object")
			}
			var fields map[string]json.RawMessage
			_ = json.Unmarshal(body, &fields)
			if len(fields) == 0 {
				return empty, fail(422, "empty_patch", "Supply at least one field")
			}
			for _, v := range fields {
				if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
					return empty, fail(422, "invalid_patch", "Patch values cannot be null")
				}
			}
			c.Action = "server.update"
			return h.Service.Update(r.Context(), *c, id, p)
		}

		if len(parts) == 2 && parts[1] == "operator-agreement" && r.Method == "PUT" {
			var v struct {
				Version  string `json:"version"`
				SHA256   string `json:"sha256"`
				Accepted bool   `json:"accepted"`
			}
			if err := decode(body, &v); err != nil {
				return empty, err
			}
			if !v.Accepted {
				return empty, fail(422, "acceptance_required", "Explicit acceptance is required")
			}
			c.Action = "server.agreement.accept"
			return h.Service.AcceptAgreement(r.Context(), *c, id, v.Version, v.SHA256)
		}
		if len(parts) == 2 && r.Method == "PUT" {
			switch parts[1] {
			case "owner":
				var v struct {
					ID string `json:"discord_user_id"`
				}
				if e := decode(body, &v); e != nil {
					return empty, e
				}
				c.Action = "server.transfer"
				return h.Service.Transfer(r.Context(), *c, id, v.ID)
			case "maintenance":
				var v struct {
					Enabled  *bool      `json:"enabled"`
					StartsAt *time.Time `json:"starts_at"`
				}
				if e := decode(body, &v); e != nil {
					return empty, e
				}
				var fields map[string]json.RawMessage
				_ = json.Unmarshal(body, &fields)
				if len(fields) != 1 {
					return empty, fail(422, "invalid_maintenance", "Specify exactly one of starts_at or enabled")
				}
				var at *time.Time
				if _, ok := fields["starts_at"]; ok {
					at = v.StartsAt
				} else if _, ok := fields["enabled"]; ok && v.Enabled != nil {
					if *v.Enabled {
						now := c.Now
						at = &now
					}
				} else {
					return empty, fail(422, "invalid_maintenance", "Use starts_at with a timestamp/null, or enabled with a boolean")
				}
				c.Action = "server.maintenance"
				return h.Service.Maintenance(r.Context(), *c, id, at)
			case "crowded", "platform-manda":
				var v struct {
					Enabled *bool `json:"enabled"`
				}
				if e := decode(body, &v); e != nil {
					return empty, e
				}
				if v.Enabled == nil {
					return empty, fail(422, "invalid_status", "enabled is required")
				}
				c.Action = "server." + parts[1]
				if parts[1] == "platform-manda" {
					return h.Service.SupportsPlatformManda(r.Context(), *c, id, *v.Enabled)
				}
				return h.Service.Crowded(r.Context(), *c, id, *v.Enabled)
			case "new":
				var v NewGrant
				if e := decode(body, &v); e != nil {
					return empty, e
				}
				var fields map[string]json.RawMessage
				_ = json.Unmarshal(body, &fields)
				value, ok := fields["enabled"]
				if !ok || (string(bytes.TrimSpace(value)) != "true" && string(bytes.TrimSpace(value)) != "false") {
					return empty, fail(422, "invalid_status", "enabled is required")
				}
				c.Action = "server.new"
				return h.Service.GrantNew(r.Context(), *c, id, v)
			}
		}
	}
	return empty, fail(404, "not_found", "Unknown route or method")
}

func (ids Identities) Allows(state *tls.ConnectionState, scope string) bool {
	return ids.scope(state, scope)
}
func ValidJSON(b []byte) bool { return uniqueJSON(b) == nil }
