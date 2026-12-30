// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/exportsign"
	"blustone-platformv/internal/observability"
	"blustone-platformv/internal/region"
	"blustone-platformv/internal/registry"
	"blustone-platformv/internal/webpages"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"time"
)

const browserCookie = "__Host-pv_web"
const browserLifetime = 10 * time.Minute

type browserSession struct {
	Alias      string          `json:"web_alias,omitempty"`
	Origin     string          `json:"origin,omitempty"`
	Locale     string          `json:"locale,omitempty"`
	PVID       uint32          `json:"pvid"`
	Epoch      int64           `json:"epoch"`
	Expires    time.Time       `json:"expires"`
	CSRF       string          `json:"csrf"`
	Completion json.RawMessage `json:"completion,omitempty"`
}
type browserExport struct {
	PVID    uint32          `json:"pvid"`
	Epoch   int64           `json:"epoch"`
	Expires time.Time       `json:"expires"`
	Payload json.RawMessage `json:"payload"`
}
type browserState struct {
	Sessions map[string]browserSession `json:"sessions"`
	Exports  map[string]browserExport  `json:"exports"`
}

// Sessions and export handoffs are encrypted with the player document key.
// Writes share the account transaction, including ticket consumption/deletion.
func browserDocument(ctx context.Context, s *Service, tx *sql.Tx, fn func(*browserState) error) error {
	raw, err := s.Store.ReadDocument(ctx, tx, "browser-v1")
	if err != nil {
		return err
	}
	b := browserState{}
	if len(raw) > 0 {
		if err = json.Unmarshal(raw, &b); err != nil {
			return err
		}
	}
	if b.Sessions == nil {
		b.Sessions = map[string]browserSession{}
	}
	if b.Exports == nil {
		b.Exports = map[string]browserExport{}
	}
	for key, v := range b.Sessions {
		if !s.now().Before(v.Expires) {
			delete(b.Sessions, key)
		}
	}
	for key, v := range b.Exports {
		if !s.now().Before(v.Expires) {
			delete(b.Exports, key)
		}
	}
	if err = fn(&b); err != nil {
		return err
	}
	updated, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if bytes.Equal(raw, updated) {
		return nil
	}
	return s.Store.WriteDocument(ctx, tx, "browser-v1", updated)
}
func (p Public) browserChange(ctx context.Context, fn func(*State, *sql.Tx, *browserState) error) error {
	return p.Service.change(ctx, func(st *State, tx *sql.Tx) error {
		return browserDocument(ctx, p.Service, tx, func(b *browserState) error { return fn(st, tx, b) })
	})
}
func browserEpoch(ctx context.Context, tx *sql.Tx, id uint32, epoch int64, now time.Time) error {
	var current int64
	var frozen bool
	var resume sql.NullInt64
	if err := tx.QueryRowContext(ctx, "SELECT credential_epoch,frozen,resume_at FROM accounts WHERE pvid=?", id).Scan(&current, &frozen, &resume); err != nil {
		return err
	}
	if current != epoch || (frozen && (!resume.Valid || now.Unix() < resume.Int64)) {
		return errors.New("browser session unavailable")
	}
	return nil
}
func (p Public) putBrowser(ctx context.Context, tx *sql.Tx, b *browserState, id uint32, payload any, rawToken, csrf, locale, origin string) error {
	var epoch int64
	if err := tx.QueryRowContext(ctx, "SELECT credential_epoch FROM accounts WHERE pvid=?", id).Scan(&epoch); err != nil {
		return err
	}
	if err := browserEpoch(ctx, tx, id, epoch, p.Service.now()); err != nil {
		return err
	}
	if len(b.Sessions) >= 1000 {
		return errors.New("too many browser sessions")
	}
	v := browserSession{Origin: origin, Locale: webpages.Locale(locale), PVID: id, Epoch: epoch, Expires: p.Service.now().Add(browserLifetime), CSRF: csrf}
	if alias := webAlias(ctx); alias != "" {
		v.Alias = alias
		v.Expires = p.Service.now().Add(p.Service.Web.Browser)
	}
	if payload != nil {
		var err error
		v.Completion, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}
	b.Sessions[digest(rawToken)] = v
	return nil
}
func setBrowserCookie(w http.ResponseWriter, value string, clearAlias bool) {
	// Independent OAuth completions need their own session even if the same
	// browser used My Info before. Keep the long-lived device proof intact.
	if clearAlias {
		http.SetCookie(w, &http.Cookie{Name: "__Host-blustone_grant", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	}
	setAccountCookie(w, value, 600)
}
func setAccountCookie(w http.ResponseWriter, value string, seconds int) {
	http.SetCookie(w, &http.Cookie{Name: browserCookie, Value: value, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: seconds})
}
func (p Public) newBrowserSession(w http.ResponseWriter, r *http.Request, id uint32, payload any, locale, replaceBrowser string) error {
	raw, err := token()
	if err != nil {
		return err
	}
	csrf, err := token()
	if err != nil {
		return err
	}
	err = p.browserChange(r.Context(), func(_ *State, tx *sql.Tx, b *browserState) error {
		// Retire the initiating My Info cookie without revoking the game session.
		if replaceBrowser != "" {
			delete(b.Sessions, replaceBrowser)
		}
		return p.putBrowser(r.Context(), tx, b, id, payload, raw, csrf, locale, p.browserOrigin(r))
	})
	if err == nil {
		setBrowserCookie(w, raw, p.Service.Web.Enabled)
	}
	return err
}

func (p Public) openAccount(w http.ResponseWriter, r *http.Request) {
	values := r.URL.Query()["web_token"]
	alias := webAlias(r.Context())
	if p.Service.Web.Enabled && alias == "" || !p.Service.Web.Enabled && (len(values) != 1 || len(values[0]) != 43) {
		webFailure(w, r, "expired")
		return
	}
	raw, err := token()
	if err != nil {
		webFailure(w, r, "unavailable")
		return
	}
	csrf, err := token()
	if err != nil {
		webFailure(w, r, "unavailable")
		return
	}
	err = p.browserChange(r.Context(), func(st *State, tx *sql.Tx, b *browserState) error {
		if p.Service.Web.Enabled {
			g, e := p.Service.checkWeb(r.Context(), tx, st, alias)
			if e != nil {
				return e
			}
			for key, v := range b.Sessions {
				if v.Alias == alias {
					delete(b.Sessions, key)
				}
			}
			return p.putBrowser(r.Context(), tx, b, g.PVID, nil, raw, csrf, r.URL.Query().Get("lang"), p.Service.PublicURL)
		}
		key := "link:" + digest(values[0])
		ticket, ok := st.Attempts[key]
		if !ok || !p.Service.now().Before(ticket.Expires) {
			return errors.New("ticket unavailable")
		}
		if err := browserEpoch(r.Context(), tx, ticket.LinkPVID, ticket.LinkEpoch, p.Service.now()); err != nil {
			return err
		}
		if err := p.putBrowser(r.Context(), tx, b, ticket.LinkPVID, nil, raw, csrf, r.URL.Query().Get("lang"), p.Service.PublicURL); err != nil {
			return err
		}
		delete(st.Attempts, key)
		return nil
	})
	if err != nil {
		webFailure(w, r, "expired")
		return
	}
	seconds := 600
	if p.Service.Web.Enabled {
		seconds = int(p.Service.Web.Browser / time.Second)
	}
	setAccountCookie(w, raw, seconds)
	http.Redirect(w, r, webpages.Page(r.URL.Query().Get("lang"), "account"), http.StatusSeeOther)
}

// Browser actions require an exact public Origin plus a session CSRF token.
// Account ownership is rechecked inside every account transaction; no CORS or
// localStorage token handling is needed when the CDN routes one public origin.
func (p Public) browserAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.RawQuery != "" {
		send(w, 400, map[string]string{"error": "invalid_request"})
		return
	}
	if r.URL.Path == "/web-api/contact" {
		p.contact(w, r)
		return
	}
	if r.URL.Path == "/web-api/support" && r.Method == "GET" {
		send(w, 200, map[string]string{"support_contact": p.Service.SupportContact})
		return
	}
	if r.URL.Path == "/web-api/cancel-deletion" {
		p.guestCancellation(w, r)
		return
	}
	if r.URL.Path == "/web-api/export/redeem" {
		p.redeemExport(w, r)
		return
	}
	if r.Method != "GET" && r.Method != "POST" {
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
		return
	}
	if r.Method == "POST" && r.Header.Get("Origin") != p.browserOrigin(r) {
		send(w, 403, map[string]string{"error": "origin_required"})
		return
	}
	cookie, err := r.Cookie(browserCookie)
	if err != nil || len(cookie.Value) != 43 {
		send(w, 401, map[string]string{"error": "session_expired"})
		return
	}
	var session browserSession
	var result any
	var begin *Attempt
	err = p.browserChange(r.Context(), func(st *State, tx *sql.Tx, b *browserState) error {
		key := digest(cookie.Value)
		var ok bool
		session, ok = b.Sessions[key]
		if !ok || !p.Service.now().Before(session.Expires) || (session.Origin != "" && session.Origin != p.browserOrigin(r)) || (session.Origin == "" && p.browserOrigin(r) != p.Service.PublicURL) {
			return errBrowserAuth
		}
		if err := browserEpoch(r.Context(), tx, session.PVID, session.Epoch, p.Service.now()); err != nil {
			return errBrowserAuth
		}
		if r.Method == "POST" && r.Header.Get("X-CSRF-Token") != session.CSRF {
			return errBrowserCSRF
		}
		// Presentation only: a deliberate static-page language switch updates
		// this browser session, never account identity or authorization.
		if lang := r.Header.Get("X-Page-Language"); lang != "" {
			session.Locale = webpages.Locale(lang)
			b.Sessions[key] = session
		}
		var grant webLogin
		readOnly := false
		if session.Alias != "" {
			if !p.Service.Web.Enabled || session.Alias != webAlias(r.Context()) {
				return errBrowserAuth
			}
			var checkErr error
			grant, checkErr = p.Service.checkWeb(r.Context(), tx, st, session.Alias)
			if checkErr != nil || grant.PVID != session.PVID {
				return errBrowserAuth
			}
			readOnly = !p.Service.now().Before(grant.ElevatedUntil)
			if readOnly && r.URL.Path != "/web-api/me" && r.URL.Path != "/web-api/logout" {
				return errWebReadOnly
			}
		} else if p.Service.Web.Enabled {
			// An OAuth completion cookie must never become a My Info credential.
			if webAlias(r.Context()) != "" || r.URL.Path != "/web-api/me" && r.URL.Path != "/web-api/complete" && r.URL.Path != "/web-api/logout" {
				return errBrowserAuth
			}
			readOnly = true
		}
		switch r.URL.Path {
		case "/web-api/me":
			if r.Method != "GET" {
				return errBrowserMethod
			}
			var nickname string
			if err := tx.QueryRowContext(r.Context(), "SELECT nickname FROM accounts WHERE pvid=?", session.PVID).Scan(&nickname); err != nil {
				return err
			}
			identity := Identity{PVID: session.PVID}
			linked := false
			for _, v := range st.Links {
				if v.PVID == session.PVID {
					identity = v
					linked = true
					break
				}
			}
			stats, err := p.Service.statisticsTx(r.Context(), tx, st, session.PVID)
			if err != nil {
				return err
			}
			stats.omitPullHistory()
			for i := range stats.Records {
				if err := stats.Records[i].loadLeaders(r.Context(), tx, session.PVID); err != nil {
					return err
				}
			}
			profile := p.Service.browserPhotoURL(identity)
			worldNames := map[int32]string{}
			if p.Service.Registry != nil {
				if catalog, err := p.Service.Registry.Repo.Read(r.Context()); err == nil {
					for _, visit := range stats.WorldTimeline {
						if world, ok := catalog.Servers[visit.ServerID]; ok {
							text := world.Localizations[webpages.Native(session.Locale)]
							if text.Name == "" {
								text = world.Localizations["en"]
							}
							if text.Name == "" && len(world.Languages) > 0 {
								text = world.Localizations[world.Languages[0]]
							}
							if text.Name != "" {
								worldNames[visit.ServerID] = text.Name
							}
						}
					}
				}
			}
			details := map[string]any{"pvid": session.PVID, "display_name": displayName(identity, nickname), "profile_url": profile, "profile_origin": p.Service.ProfileOrigin, "discord_linked": linked, "statistics": stats, "world_names": worldNames, "csrf_token": session.CSRF, "expires_at": session.Expires, "support_contact": p.Service.SupportContact}
			details["deletion_grace_seconds"] = int(p.Service.DeletionGrace / time.Second)
			details["read_only"] = readOnly
			if session.Alias != "" {
				details["elevated_until"] = grant.ElevatedUntil
			}
			if p.browserOrigin(r) == p.Service.PublicURL {
				prefs, err := region.Load(r.Context(), tx, session.PVID, p.Service.now())
				if err != nil {
					return err
				}
				for k, v := range countryView(prefs) {
					details[k] = v
				}
				details["supported_country_codes"] = region.Codes()
			}
			result = details
		case "/web-api/country":
			if r.Method != "POST" {
				return errBrowserMethod
			}
			origin, err := url.Parse(p.Service.PublicURL)
			if err != nil || r.Host != origin.Host || r.Header.Get("Origin") != p.Service.PublicURL {
				return errBrowserNotFound
			}
			var choice countryChoice
			if readBrowserJSON(w, r, &choice) != nil {
				return errBrowserInput
			}
			result, err = p.Service.chooseCountry(r.Context(), tx, session.PVID, choice)
			return err
		case "/web-api/complete":
			if r.Method != "POST" {
				return errBrowserMethod
			}
			if len(session.Completion) == 0 {
				return errBrowserGone
			}
			result = json.RawMessage(session.Completion)
			session.Completion = nil
			b.Sessions[key] = session
		case "/web-api/link":
			if r.Method != "POST" {
				return errBrowserMethod
			}
			for _, v := range st.Links {
				if v.PVID == session.PVID {
					return errBrowserGone
				}
			}
			begin = &Attempt{WebAlias: session.Alias, Locale: session.Locale, LinkPVID: session.PVID, LinkEpoch: session.Epoch, ReturnBrowser: digest(cookie.Value)}
		case "/web-api/delete":
			observability.Operation(r.Context(), "account_deletion")
			if r.Method != "POST" {
				return errBrowserMethod
			}
			var body struct {
				Confirm uint32 `json:"confirm_pvid"`
			}
			if readBrowserJSON(w, r, &body) != nil || body.Confirm != session.PVID {
				return errBrowserInput
			}
			servers, err := p.Service.Servers(r.Context())
			if err != nil {
				return err
			}
			actor := ""
			identity := Identity{PVID: session.PVID}
			for k, v := range st.Links {
				if v.PVID == session.PVID {
					actor = k
					identity = v
					break
				}
			}
			if actor != "" {
				if err = p.Service.Registry.CanEraseOwner(r.Context(), actor); err != nil {
					return err
				}
			}
			deletion, err := p.Service.dataRequestIdentity(r.Context(), tx, st, actor, identity, "deletion", session.PVID, servers)
			if err != nil {
				return err
			}
			for k, v := range b.Sessions {
				if v.PVID == session.PVID {
					delete(b.Sessions, k)
				}
			}
			for k, v := range b.Exports {
				if v.PVID == session.PVID {
					delete(b.Exports, k)
				}
			}
			result = map[string]bool{"deleted": true}
			if deletion.DeleteAt != nil {
				result = map[string]any{"delete_at": deletion.DeleteAt, "cancel_code": deletion.CancelCode}
			}
		case "/web-api/export":
			observability.Operation(r.Context(), "pv_export")
			if r.Method != "POST" {
				return errBrowserMethod
			}
			for k, v := range b.Exports {
				if v.PVID == session.PVID {
					delete(b.Exports, k)
				}
			}
			if len(b.Exports) >= 100 {
				return errBrowserGone
			}
			var selection struct {
				Request string `json:"request_id"`
			}
			if err := readBrowserJSON(w, r, &selection); err != nil {
				return err
			}
			scope := "platform-v"
			var payload json.RawMessage
			var err error
			if selection.Request == "" {
				payload, err = p.Service.pvBrowserExport(r.Context(), tx, st, session.PVID)
			} else {
				// An ID supplied by DM never authorizes access on its own.
				scope = "combined"
				payload, err = p.Service.completedArchive(st, session.PVID, selection.Request)
			}
			if err != nil {
				return err
			}
			ticket, err := token()
			if err != nil {
				return err
			}
			expires := p.Service.now().Add(5 * time.Minute)
			b.Exports[digest(ticket)] = browserExport{PVID: session.PVID, Epoch: session.Epoch, Expires: expires, Payload: payload}
			result = map[string]any{"download_url": p.Service.PublicURL + webpages.Page(session.Locale, "export") + "#" + ticket, "expires_at": expires, "scope": scope}
		case "/web-api/logout":
			if r.Method != "POST" {
				return errBrowserMethod
			}
			delete(b.Sessions, key)
			delete(st.Web, session.Alias)
			result = map[string]bool{"signed_out": true}
		default:
			return errBrowserNotFound
		}
		return nil
	})
	if err != nil {
		browserError(w, err)
		return
	}
	if begin != nil {
		// Return an explicitly authorized login-origin URL with a one-use ticket. Creating the
		// OAuth redirect itself is a top-level navigation, preserving mobile flows.
		ticket, err := token()
		if err != nil {
			browserError(w, err)
			return
		}
		err = p.Service.change(r.Context(), func(st *State, tx *sql.Tx) error {
			if err := browserEpoch(r.Context(), tx, begin.LinkPVID, begin.LinkEpoch, p.Service.now()); err != nil {
				return errBrowserAuth
			}
			if len(st.Attempts) >= 1000 {
				return errors.New("too many pending logins")
			}
			begin.Expires = p.Service.now().Add(browserLifetime)
			if begin.WebAlias != "" {
				g, e := p.Service.checkWeb(r.Context(), tx, st, begin.WebAlias)
				if e != nil || !p.Service.now().Before(g.ElevatedUntil) {
					return errWebReadOnly
				}
				if begin.Expires.After(g.ElevatedUntil) {
					begin.Expires = g.ElevatedUntil
				}
			}
			st.Attempts["link:"+digest(ticket)] = *begin
			return nil
		})
		if err != nil {
			browserError(w, err)
			return
		}
		address := "/oauth/discord/start?web_token=" + ticket
		if p.Service.loginOrigin() != p.Service.PublicURL {
			address = p.Service.loginOrigin() + address
		}
		result = map[string]string{"authorize_url": address, "authorize_origin": p.Service.loginOrigin()}
	}
	send(w, 200, result)
}

var errWebReadOnly = errors.New("fresh_login_required")
var errBrowserAuth = errors.New("session_expired")
var errBrowserCSRF = errors.New("csrf_required")
var errBrowserInput = errors.New("invalid_request")
var errBrowserGone = errors.New("operation_unavailable")
var errBrowserMethod = errors.New("method_not_allowed")
var errBrowserNotFound = errors.New("not_found")

func browserError(w http.ResponseWriter, err error) {
	code, name := 503, "service_unavailable"
	var fault *registry.Fault
	if errors.As(err, &fault) && fault.Code == "last_pv_owner" {
		code, name = 409, "transfer_platform_ownership_first"
	}
	switch err {
	case errCountryLocked, errCountryChanged:
		code, name = 409, err.Error()
	case errBrowserAuth:
		code, name = 401, err.Error()
	case errBrowserCSRF, errWebReadOnly:
		code, name = 403, err.Error()
	case errBrowserInput:
		code, name = 400, err.Error()
	case errBrowserGone, errCancel:
		code, name = 410, err.Error()
	case errBrowserMethod:
		code, name = 405, err.Error()
	case errBrowserNotFound:
		code, name = 404, err.Error()
	}
	send(w, code, map[string]string{"error": name})
}
func readBrowserJSON(w http.ResponseWriter, r *http.Request, target any) error {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return errBrowserInput
	}
	raw, err := ioReadBrowser(w, r)
	if err != nil {
		return err
	}
	if !registry.ValidJSON(raw) {
		return errBrowserInput
	}
	return decode(raw, target)
}
func ioReadBrowser(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	return io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
}

// A PV-only snapshot never dispatches work to game servers, including for a guest. It
// contains no OTP/vs_token, browser session, CSRF token or export capability.
func (s *Service) pvBrowserExport(ctx context.Context, tx *sql.Tx, st *State, id uint32) (json.RawMessage, error) {
	actor := ""
	identity := Identity{PVID: id}
	for key, v := range st.Links {
		if v.PVID == id {
			actor = key
			identity = v
			break
		}
	}
	servers, err := s.Servers(ctx)
	if err != nil {
		return nil, err
	}
	request, err := s.dataRequestIdentity(ctx, tx, st, actor, identity, "export", 0, servers, true)
	if err != nil {
		return nil, err
	}
	return request.SignedExport, nil
}
func (p Public) redeemExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	if r.Header.Get("Origin") != p.browserOrigin(r) {
		send(w, 403, map[string]string{"error": "origin_required"})
		return
	}
	var body struct {
		Ticket string `json:"ticket"`
	}
	if readBrowserJSON(w, r, &body) != nil || len(body.Ticket) != 43 {
		browserError(w, errBrowserInput)
		return
	}
	var data []byte
	err := p.browserChange(r.Context(), func(_ *State, tx *sql.Tx, b *browserState) error {
		key := digest(body.Ticket)
		v, ok := b.Exports[key]
		if !ok || !p.Service.now().Before(v.Expires) {
			return errBrowserGone
		}
		if err := browserEpoch(r.Context(), tx, v.PVID, v.Epoch, p.Service.now()); err != nil {
			return errBrowserGone
		}
		var archive exportsign.ArchiveEnvelope
		if json.Unmarshal(v.Payload, &archive) != nil || archive.Format != exportsign.ArchiveFormat || len(archive.Archive) == 0 {
			return errBrowserGone
		}
		data = archive.Archive
		delete(b.Exports, key)
		return nil
	})
	if err != nil {
		browserError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="Blustone-Export.zip"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(200)
	_, _ = w.Write(data)
}

// The normal My Info export remains PV-only. For a large combined export,
// reuse the immutable archive for up to 24 hours without queuing another job.
func (s *Service) completedArchive(st *State, id uint32, request string) (json.RawMessage, error) {
	v, ok := st.Requests[request]
	if !ok || v.Kind != "export" || v.PVID != id || v.Owner == "" || st.Links[v.Owner].PVID != id || v.PVStatus != "completed" || len(v.SignedExport) == 0 || !s.now().Before(v.CreatedAt.Add(24*time.Hour)) {
		return nil, errBrowserGone
	}
	return v.SignedExport, nil
}
