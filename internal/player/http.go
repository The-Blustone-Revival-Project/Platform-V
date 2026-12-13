// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func validActor(v string) bool { return registry.ValidDiscordID(v) }
func send(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}
func failure(w http.ResponseWriter, e error) {
	status := 503
	code := "service_unavailable"
	switch e.Error() {
	case "invalid_notification_preferences", "invalid_request_kind", "confirmation_required", "resume_requires_freeze", "resume_must_be_future", "invalid_avatar", "invalid_avatar_image", "avatar_too_large":
		status = 422
		code = "invalid_request"
	case "photo_changed_retry":
		status = 409
		code = "photo_changed_retry"
	}
	if errors.Is(e, ErrNotLinked) {
		status = 404
		code = "not_linked"
	}
	if e.Error() == "idempotency_conflict" {
		status = 409
		code = "idempotency_conflict"
	}
	if e == sql.ErrNoRows {
		status = 404
		code = "not_found"
	}
	send(w, status, map[string]any{"error": map[string]string{"code": code, "message": "Request could not be completed"}})
}
func cleanRequest(r Request) any {
	ext := []map[string]any{}
	for _, v := range r.External {
		ext = append(ext, map[string]any{"server_id": v.ServerID, "status": v.Status})
	}
	return map[string]any{"id": r.ID, "pvid": r.PVID, "kind": r.Kind, "created_at": r.CreatedAt, "pv_status": r.PVStatus, "external": ext}
}

type Handler struct {
	Service     *Service
	Identities  registry.Identities
	PhotoClient *http.Client
	Log         *slog.Logger
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	tracked := &statusWriter{ResponseWriter: w, status: 200}
	w = tracked
	defer func() {
		if h.Log != nil {
			h.Log.Info("player_request", "method", r.Method, "status", tracked.status, "duration_ms", time.Since(start).Milliseconds())
		}
	}()
	if !h.Identities.Allows(r.TLS, "manage") {
		send(w, 403, map[string]string{"error": "untrusted_service"})
		return
	}
	actor := r.Header.Get("X-Discord-User-ID")
	if len(r.Header.Values("X-Discord-User-ID")) != 1 || !validActor(actor) {
		send(w, 400, map[string]string{"error": "invalid_actor"})
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/internal/natara/v1/players/")
	if path == r.URL.Path || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	if r.Method == "GET" {
		h.get(w, r, actor, path)
		return
	}
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || media != "application/json" {
		send(w, 415, map[string]string{"error": "use_json"})
		return
	}
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if e != nil {
		send(w, 413, map[string]string{"error": "too_large"})
		return
	}
	if !registry.ValidJSON(body) {
		send(w, 400, map[string]string{"error": "invalid_json"})
		return
	}
	if path == "me/photo" && r.Method == "PUT" {
		var v struct {
			AvatarHash *string `json:"avatar_hash"`
		}
		if decode(body, &v) != nil || v.AvatarHash == nil || h.PhotoClient == nil {
			send(w, 422, map[string]string{"error": "invalid_photo_request"})
			return
		}
		if e = h.Service.RefreshPhoto(r.Context(), actor, *v.AvatarHash, h.PhotoClient); e != nil {
			failure(w, e)
			return
		}
		linked, e := h.Service.Linked(r.Context(), actor)
		if e != nil {
			failure(w, e)
			return
		}
		send(w, 200, map[string]any{"data": map[string]any{"profile_url": func() string {
			if linked.Photo == "" {
				return ""
			}
			return h.Service.PublicURL + "/profiles/" + linked.Photo
		}()}})
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(r.Header.Values("Idempotency-Key")) != 1 || !validKey(key) {
		send(w, 400, map[string]string{"error": "idempotency_key_required"})
		return
	}
	var fn func(*State, *sql.Tx) (any, error)
	switch {
	case strings.HasPrefix(path, "requests/") && r.Method == "PUT":
		parts := strings.Split(path, "/")
		if len(parts) != 4 || parts[2] != "servers" {
			http.NotFound(w, r)
			return
		}
		sid, e := strconv.ParseInt(parts[3], 10, 32)
		if e != nil || sid <= 0 {
			http.NotFound(w, r)
			return
		}
		servers, e := h.Service.Servers(r.Context())
		if e != nil {
			send(w, 503, map[string]string{"error": "registry_unavailable"})
			return
		}
		server, ok := servers.Servers[int32(sid)]
		if !ok || (servers.Roles[actor] != registry.PVOwner && (servers.Roles[actor] != registry.ServerOwner || server.Owner != actor)) {
			send(w, 403, map[string]string{"error": "server_owner_required"})
			return
		}
		var v struct {
			Status string `json:"status"`
		}
		if decode(body, &v) != nil || (v.Status != "reported_completed" && v.Status != "unconfirmed") {
			send(w, 422, map[string]string{"error": "invalid_status"})
			return
		}
		fn = func(st *State, _ *sql.Tx) (any, error) {
			req, ok := st.Requests[parts[1]]
			if !ok {
				return nil, sql.ErrNoRows
			}
			found := false
			for i := range req.External {
				if req.External[i].ServerID == int32(sid) {
					req.External[i].Status = v.Status
					found = true
				}
			}
			if !found {
				return nil, sql.ErrNoRows
			}
			for k, m := range st.Mail {
				if m.RequestID == req.ID && m.ServerID == int32(sid) {
					m.Done = true
					st.Mail[k] = m
				}
			}
			st.Requests[req.ID] = req
			return map[string]any{"server_id": sid, "status": v.Status}, nil
		}
	case path == "me/notifications" && r.Method == "PUT":
		var v NotificationPreferences
		if decode(body, &v) != nil {
			send(w, 400, map[string]string{"error": "invalid_notification_preferences"})
			return
		}
		if v.Servers == nil {
			v.Servers = []int32{}
		}
		fn = func(st *State, tx *sql.Tx) (any, error) {
			if _, ok := st.Links[actor]; !ok {
				return nil, ErrNotLinked
			}
			e := h.Service.setNotificationPreferences(r.Context(), tx, actor, v)
			return v, e
		}
	case path == "me/display-name" && r.Method == "PUT":
		var v struct {
			Name *string `json:"display_name"`
		}
		var fields map[string]json.RawMessage
		if decode(body, &v) != nil || json.Unmarshal(body, &fields) != nil {
			send(w, 400, map[string]string{"error": "invalid_json"})
			return
		}
		if _, ok := fields["display_name"]; !ok {
			send(w, 400, map[string]string{"error": "display_name_required"})
			return
		}
		if v.Name != nil && !validDisplayName(*v.Name) {
			send(w, 422, map[string]string{"error": "invalid_display_name"})
			return
		}
		fn = func(st *State, tx *sql.Tx) (any, error) {
			identity, ok := st.Links[actor]
			if !ok {
				return nil, ErrNotLinked
			}
			identity.DisplayNameOverride = v.Name
			st.Links[actor] = identity
			var nickname string
			if e := tx.QueryRowContext(r.Context(), "SELECT nickname FROM accounts WHERE pvid=?", identity.PVID).Scan(&nickname); e != nil {
				return nil, e
			}
			return map[string]any{"display_name": displayName(identity, nickname)}, nil
		}
	case path == "me/revoke" && r.Method == "POST":
		var empty struct{}
		if decode(body, &empty) != nil {
			send(w, 400, map[string]string{"error": "invalid_json"})
			return
		}
		fn = func(st *State, tx *sql.Tx) (any, error) {
			e := h.Service.Revoke(r.Context(), tx, st, actor)
			return map[string]bool{"revoked": true}, e
		}
	case path == "me/requests" && r.Method == "POST":
		var v struct {
			Kind    string `json:"kind"`
			Confirm uint32 `json:"confirm_pvid"`
		}
		if decode(body, &v) != nil {
			send(w, 400, map[string]string{"error": "invalid_json"})
			return
		}
		servers, e := h.Service.Servers(r.Context())
		if e != nil {
			send(w, 503, map[string]string{"error": "registry_unavailable"})
			return
		}
		if v.Kind == "deletion" {
			if e = h.Service.Registry.CanEraseOwner(r.Context(), actor); e != nil {
				var fault *registry.Fault
				if errors.As(e, &fault) && fault.Code == "last_pv_owner" {
					send(w, 409, map[string]string{"error": "transfer_platform_ownership_first"})
				} else {
					send(w, 503, map[string]string{"error": "registry_unavailable"})
				}
				return
			}
		}
		fn = func(st *State, tx *sql.Tx) (any, error) {
			result, e := h.Service.DataRequest(r.Context(), tx, st, actor, v.Kind, v.Confirm, servers)
			return cleanRequest(result), e
		}
	case strings.HasSuffix(path, "/freeze") && r.Method == "PUT":
		parts := strings.Split(path, "/")
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		id, e := strconv.ParseUint(parts[0], 10, 32)
		if e != nil || id == 0 {
			http.NotFound(w, r)
			return
		}
		servers, e := h.Service.Servers(r.Context())
		if e != nil {
			send(w, 503, map[string]string{"error": "registry_unavailable"})
			return
		}
		if servers.Roles[actor] != registry.PVOwner {
			send(w, 403, map[string]string{"error": "pv_owner_required"})
			return
		}
		var v struct {
			Frozen *bool      `json:"frozen"`
			Resume *time.Time `json:"resume_at"`
		}
		if decode(body, &v) != nil || v.Frozen == nil {
			send(w, 400, map[string]string{"error": "invalid_freeze"})
			return
		}
		fn = func(st *State, tx *sql.Tx) (any, error) {
			e := h.Service.Freeze(r.Context(), tx, uint32(id), *v.Frozen, v.Resume)
			return map[string]any{"pvid": id, "frozen": *v.Frozen, "resume_at": v.Resume}, e
		}
	default:
		http.NotFound(w, r)
		return
	}
	out, replayed, e := h.Service.Command(r.Context(), actor, key, digest(r.Method+" "+path+" "+string(body)), fn)
	if e != nil {
		failure(w, e)
		return
	}
	if e := h.Service.CompleteDeletions(r.Context()); e != nil {
		send(w, 503, map[string]string{"error": "cleanup_pending"})
		return
	}
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	send(w, 200, map[string]any{"data": out})
}
func decode(b []byte, v any) error {
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	return d.Decode(v)
}
func (h Handler) get(w http.ResponseWriter, r *http.Request, actor, path string) {
	if path == "me/notifications" {
		if _, e := h.Service.Linked(r.Context(), actor); e != nil {
			failure(w, e)
			return
		}
		p, e := h.Service.NotificationPreferences(r.Context(), actor)
		if e != nil {
			failure(w, e)
			return
		}
		send(w, 200, map[string]any{"data": p})
		return
	}
	if path == "me" {
		v, e := h.Service.Linked(r.Context(), actor)
		if e != nil {
			failure(w, e)
			return
		}
		record, e := h.Service.Store.Lookup(r.Context(), v.PVID)
		if e != nil {
			failure(w, e)
			return
		}
		photo, e := h.Service.ProfileURL(r.Context(), v.PVID)
		if e != nil {
			failure(w, e)
			return
		}
		send(w, 200, map[string]any{"data": map[string]any{"pvid": v.PVID, "discord_user_id": actor, "display_name": displayName(v, record.Account.Nickname), "discord_display_name": v.DiscordName, "display_name_override": v.DisplayNameOverride, "profile_url": photo, "frozen": record.Frozen && (record.ResumeAt == nil || h.Service.now().Before(*record.ResumeAt)), "resume_at": record.ResumeAt, "support_contact": h.Service.SupportContact}})
		return
	}
	parts := strings.Split(path, "/")
	if len(parts) < 2 || parts[0] != "me" || parts[1] != "requests" {
		http.NotFound(w, r)
		return
	}
	var result any
	status := 200
	e := h.Service.change(r.Context(), func(st *State, _ *sql.Tx) error {
		if len(parts) == 2 {
			list := []any{}
			for _, v := range st.Requests {
				if v.Owner == actor {
					list = append(list, cleanRequest(v))
				}
			}
			result = list
			return nil
		}
		v, ok := st.Requests[parts[2]]
		if !ok || v.Owner != actor {
			return sql.ErrNoRows
		}
		if len(parts) == 3 {
			result = cleanRequest(v)
			return nil
		}
		if len(parts) == 4 && parts[3] == "export" && v.Kind == "export" {
			if len(v.Export) == 0 {
				return sql.ErrNoRows
			}
			result = v.Export
			return nil
		}
		return sql.ErrNoRows
	})
	if e != nil {
		failure(w, e)
		return
	}
	send(w, status, map[string]any{"data": result})
}

// TokenHandler is a private logical account endpoint reached through transport,
// not an unauthenticated public credential-management endpoint.
func (s *Service) TokenHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || media != "application/x-www-form-urlencoded" || r.URL.RawQuery != "" {
		send(w, 400, map[string]string{"error": "invalid_form"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if r.ParseForm() != nil {
		w.WriteHeader(400)
		return
	}
	for _, v := range r.PostForm {
		if len(v) != 1 {
			w.WriteHeader(400)
			return
		}
	}
	id, e := strconv.ParseUint(r.PostForm.Get("pvid"), 10, 32)
	if e != nil || id == 0 || r.PostForm.Get("app_code") != s.AccountsApp() {
		send(w, 200, map[string]any{"result_code": 2005, "ret_data": map[string]string{"token": ""}})
		return
	}
	t, e := s.WebToken(r.Context(), uint32(id), r.PostForm.Get("otp"))
	if e != nil {
		send(w, 200, map[string]any{"result_code": 2005, "ret_data": map[string]string{"token": ""}})
		return
	}
	send(w, 200, map[string]any{"result_code": 1, "ret_data": map[string]string{"token": t}})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) { w.status = code; w.ResponseWriter.WriteHeader(code) }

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
