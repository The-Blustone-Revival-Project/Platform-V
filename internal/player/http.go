// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/nicknames"
	"blustone-platformv/internal/observability"
	"blustone-platformv/internal/pushoptions"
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
	case errDeletionPending.Error(), errCancel.Error():
		status = 409
		code = e.Error()
	case "invalid_notification_preferences", "invalid_request_kind", "confirmation_required", "resume_requires_freeze", "resume_must_be_future", "invalid_avatar", "invalid_avatar_image", "avatar_too_large":
		status = 422
		code = "invalid_request"
	case "time_zone_changed":
		status = 409
		code = e.Error()
	case "invalid_time_zone":
		status = 422
		code = e.Error()
	case "world_unavailable":
		status = 409
		code = "world_unavailable"
	case "export_signature_unavailable":
		status = 409
		code = "export_signature_unavailable"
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
	for _, ne := range []error{nicknames.ErrInvalid, nicknames.ErrSpace, nicknames.ErrLength, nicknames.ErrBlocked, nicknames.ErrReserved, nicknames.ErrTaken, nicknames.ErrConfirmed} {
		if errors.Is(e, ne) {
			status = 422
			code = ne.Error()
			if errors.Is(e, nicknames.ErrTaken) || errors.Is(e, nicknames.ErrConfirmed) {
				status = 409
			}
		}
	}
	if e == sql.ErrNoRows {
		status = 404
		code = "not_found"
	}
	send(w, status, map[string]any{"error": map[string]string{"code": code, "message": "Request could not be completed"}})
}
func cleanRequest(r Request) any {
	services := r.Services
	if services == nil {
		services = []ServiceProgress{}
	}
	ext := []map[string]any{}
	for _, v := range r.External {
		ext = append(ext, map[string]any{"server_id": v.ServerID, "status": v.Status})
	}
	return map[string]any{"id": r.ID, "pvid": r.PVID, "kind": r.Kind, "created_at": r.CreatedAt, "pv_status": r.PVStatus, "delete_at": r.DeleteAt, "external": ext, "service_messages": services}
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
	// Keep cancellation and idempotent request replay available while frozen.
	if strings.HasPrefix(path, "me/") && path != "me/cancel-deletion" && path != "me/requests" {
		if err := h.Service.change(r.Context(), func(st *State, _ *sql.Tx) error {
			if _, pending := scheduled(st.Requests, st.Links[actor].PVID); pending {
				return errDeletionPending
			}
			return nil
		}); err != nil {
			failure(w, err)
			return
		}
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
		send(w, 200, map[string]any{"data": map[string]any{"profile_url": h.Service.profileURL(linked)}})
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(r.Header.Values("Idempotency-Key")) != 1 || !validKey(key) {
		send(w, 400, map[string]string{"error": "idempotency_key_required"})
		return
	}
	if path == "me/world-mail" && r.Method == "POST" {
		h.worldMail(w, r, actor, key, body)
		return
	}
	if path == "me/world-supplies" && r.Method == "POST" {
		h.worldSupplies(w, r, actor, key, body)
		return
	}
	if path == "me/world-reset" && r.Method == "POST" {
		h.requestReset(w, r, actor, key, body)
		return
	}
	var fn func(*State, *sql.Tx) (any, error)
	switch {
	case path == "me/time-zone" && r.Method == "PUT":
		fn = func(st *State, tx *sql.Tx) (any, error) {
			return h.Service.supplyTimeSetting(r.Context(), st, tx, actor, body)
		}
	case path == "me/preferred-world" && r.Method == "PUT":
		pref, err := parseWorldPreference(body)
		if err != nil {
			send(w, 422, map[string]string{"error": "invalid_world_preference"})
			return
		}
		// Resolve outside the account transaction. Owner availability reads the same store.
		available := true
		var lookupErr error
		if pref.ID != nil {
			_, available, lookupErr = h.Service.Registry.Resolve(r.Context(), *pref.ID)
		}
		fn = func(st *State, _ *sql.Tx) (any, error) {
			v, ok := st.Links[actor]
			if !ok {
				return nil, ErrNotLinked
			}
			if lookupErr != nil {
				return nil, lookupErr
			}
			if !available {
				return nil, errWorldUnavailable
			}
			v.PreferredWorld = pref.ID
			st.Links[actor] = v
			return pref, nil
		}
	case path == "me/game-notifications" && r.Method == "PATCH":
		var request struct {
			Options json.RawMessage `json:"options"`
			World   *int32          `json:"server_id"`
			Global  *bool           `json:"global_do_not_disturb"`
		}
		// A null server must never silently change defaults for every world.
		var fields map[string]json.RawMessage
		if decode(body, &request) != nil || json.Unmarshal(body, &fields) != nil ||
			(fields["server_id"] != nil && (request.World == nil || *request.World <= 0)) ||
			(fields["global_do_not_disturb"] != nil && (request.Global == nil || len(fields) != 1)) {
			send(w, 400, map[string]string{"error": "invalid_game_preferences"})
			return
		}
		var patch []pushoptions.Option
		if request.Global == nil {
			var err error
			patch, err = pushoptions.Parse(request.Options)
			if err != nil {
				send(w, 422, map[string]string{"error": "invalid_game_preferences"})
				return
			}
		}
		fn = func(st *State, tx *sql.Tx) (any, error) {
			v, ok := st.Links[actor]
			if !ok {
				return nil, ErrNotLinked
			}
			ctx := r.Context()
			prefs, err := pushoptions.Load(ctx, h.Service.Store, tx, v.PVID)
			if err != nil {
				return nil, err
			}
			if request.Global != nil {
				prefs.Global = *request.Global
				if prefs.Global {
					if err = h.Service.noticeTx(ctx, tx, func(ns *noticeState) error { cancelPersonal(ns, actor); return nil }); err != nil {
						return nil, err
					}
				}
			} else {
				var world int32
				if request.World != nil {
					world = *request.World
					var visited bool
					if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM account_visits WHERE pvid=? AND server_id=?)", v.PVID, world).Scan(&visited); err != nil {
						return nil, err
					}
					if !visited {
						return nil, errWorldUnavailable
					}
				}
				if err = prefs.Patch(world, patch); err != nil {
					return nil, err
				}
			}
			if err = prefs.Save(ctx, h.Service.Store, tx, v.PVID); err != nil {
				return nil, err
			}
			return gamePreferenceView(ctx, tx, v.PVID, prefs)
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
	case (path == "me/nickname" && r.Method == "PUT") || (path == "me/nickname/availability" && r.Method == "POST"):
		var v struct {
			Nickname *string `json:"nickname"`
			Approval *struct {
				DecisionID    string `json:"decision_id"`
				Model         string `json:"model"`
				PolicyVersion string `json:"policy_version"`
			} `json:"approval"`
		}
		if decode(body, &v) != nil {
			send(w, 400, map[string]string{"error": "invalid_json"})
			return
		}
		name := v.Nickname
		if name == nil {
			send(w, 422, map[string]string{"error": "nickname_required"})
			return
		}
		approved := v.Approval != nil
		if path == "me/nickname" {
			if !h.Identities.Allows(r.TLS, "nickname_approve") {
				send(w, 403, map[string]string{"error": "nickname_approval_scope_required"})
				return
			}
			if !approved || !validKey(v.Approval.DecisionID) || !validDisplayName(v.Approval.Model) || !validDisplayName(v.Approval.PolicyVersion) {
				send(w, 422, map[string]string{"error": "approval_required"})
				return
			}
		} else if approved {
			send(w, 400, map[string]string{"error": "invalid_request"})
			return
		}
		fn = func(st *State, tx *sql.Tx) (any, error) {
			identity, ok := st.Links[actor]
			if !ok {
				return nil, ErrNotLinked
			}
			policy := h.Service.Nicknames
			if policy == nil {
				policy = nicknames.Default(nil)
			}
			clean, e := policy.Check(*name, approved)
			if e != nil {
				return nil, e
			}
			if path == "me/nickname/availability" {
				var occupied bool
				e := tx.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM nickname_claims WHERE name_key=? AND pvid<>?)", nicknames.Key(clean), identity.PVID).Scan(&occupied)
				return map[string]any{"nickname": clean, "available": !occupied}, e
			}
			approval := ""
			if approved {
				b, _ := json.Marshal(v.Approval)
				approval = string(b)
			}
			if e := h.Service.Store.AssignNicknameTx(r.Context(), tx, identity.PVID, clean, false, "natara", approval, h.Service.now()); e != nil {
				return nil, e
			}
			// Keep the historical override field inert: all consumers use accounts.nickname.
			identity.DisplayNameOverride = nil
			st.Links[actor] = identity
			return map[string]any{"nickname": clean, "display_name": clean, "nickname_confirmed": true}, nil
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
	case path == "me/cancel-deletion" && r.Method == "POST":
		if decode(body, &struct{}{}) != nil {
			send(w, 400, map[string]string{"error": "invalid_json"})
			return
		}
		fn = func(st *State, tx *sql.Tx) (any, error) {
			return map[string]bool{"cancelled": true}, h.Service.cancelDeletion(r.Context(), tx, st, actor, "")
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
		if v.Kind == "export" {
			observability.Operation(r.Context(), "pv_export")
		}
		if v.Kind == "deletion" {
			observability.Operation(r.Context(), "account_deletion")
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
	if path == "me/time-zone" {
		var out any
		err := h.Service.change(r.Context(), func(st *State, tx *sql.Tx) error {
			var e error
			out, e = h.Service.supplyTimeSetting(r.Context(), st, tx, actor, nil)
			return e
		})
		if err != nil {
			failure(w, err)
			return
		}
		send(w, 200, map[string]any{"data": out})
		return
	}
	if path == "me/reset-worlds" {
		list, err := h.Service.resetWorlds(r.Context(), actor)
		if err != nil {
			failure(w, err)
			return
		}
		send(w, 200, map[string]any{"data": list})
		return
	}
	if path == "me/preferred-world" {
		v, e := h.Service.Linked(r.Context(), actor)
		if e != nil {
			failure(w, e)
			return
		}
		send(w, 200, map[string]any{"data": worldPreference{ID: v.PreferredWorld}})
		return
	}
	if path == "me/game-notifications" {
		var view any
		err := h.Service.change(r.Context(), func(st *State, tx *sql.Tx) error {
			v, ok := st.Links[actor]
			if !ok {
				return ErrNotLinked
			}
			prefs, err := pushoptions.Load(r.Context(), h.Service.Store, tx, v.PVID)
			if err != nil {
				return err
			}
			view, err = gamePreferenceView(r.Context(), tx, v.PVID, prefs)
			return err
		})
		if err != nil {
			failure(w, err)
			return
		}
		send(w, 200, map[string]any{"data": view})
		return
	}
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
		stats, e := h.Service.Statistics(r.Context(), v.PVID)
		stats.omitPullHistory()
		if e != nil {
			failure(w, e)
			return
		}
		send(w, 200, map[string]any{"data": map[string]any{"pvid": v.PVID, "discord_user_id": actor, "display_name": displayName(v, record.Account.Nickname), "discord_display_name": v.DiscordName, "display_name_override": v.DisplayNameOverride, "profile_url": photo, "frozen": record.Frozen && (record.ResumeAt == nil || h.Service.now().Before(*record.ResumeAt)), "resume_at": record.ResumeAt, "support_contact": h.Service.SupportContact, "statistics": stats}})
		return
	}
	parts := strings.Split(path, "/")
	if len(parts) < 3 || parts[0] != "me" || parts[1] != "requests" {
		http.NotFound(w, r)
		return
	}
	var result any
	status := 200
	e := h.Service.change(r.Context(), func(st *State, _ *sql.Tx) error {
		v, ok := st.Requests[parts[2]]
		if !ok || v.Owner != actor {
			return sql.ErrNoRows
		}
		// A status read can also close overdue work after a worker outage.
		if v.Collection != nil && v.PVStatus == "pending" && !h.Service.now().Before(v.Collection.Deadline) {
			if err := h.Service.finalizeExport(st, &v); err != nil {
				return err
			}
			st.Requests[v.ID] = v
		}
		if len(parts) == 3 {
			result = cleanRequest(v)
			return nil
		}
		if len(parts) == 4 && parts[3] == "export" && v.Kind == "export" {
			if len(v.Export) == 0 && len(v.SignedExport) == 0 {
				return sql.ErrNoRows
			}
			if v.PVStatus == "pending" {
				status = 202
				result = cleanRequest(v)
				return nil
			}
			if len(v.SignedExport) == 0 {
				return errors.New("export_signature_unavailable")
			}
			result = v.SignedExport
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
	if e != nil || id == 0 || (r.PostForm.Get("app_code") != s.AccountsApp() && !s.Accounts.AllowsApp(r.PostForm.Get("app_code"))) {
		observability.Result(r.Context(), 2005)
		send(w, 200, map[string]any{"result_code": 2005, "ret_data": map[string]string{"token": ""}})
		return
	}
	t, e := s.WebToken(accounts.WithApp(r.Context(), r.PostForm.Get("app_code")), uint32(id), r.PostForm.Get("otp"))
	if e != nil {
		observability.Result(r.Context(), 2005)
		send(w, 200, map[string]any{"result_code": 2005, "ret_data": map[string]string{"token": ""}})
		return
	}
	observability.Result(r.Context(), 1)
	if s.Web.Enabled {
		w.Header().Set("X-Blustone-Web-TTL", strconv.Itoa(int(s.Web.Lifetime/time.Second)))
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
