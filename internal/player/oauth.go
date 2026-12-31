// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/observability"
	"blustone-platformv/internal/webpages"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type DiscordUser struct {
	ID            string `json:"id"`
	Discriminator string `json:"discriminator"`
	Avatar        string `json:"avatar"`
	Username      string `json:"username"`
	GlobalName    string `json:"global_name"`
}

// Discord abstracts the remote provider so callback semantics can be exercised
// without real accounts, credentials or a dependency on Discord availability.
type Discord interface {
	Authorization(state, challenge string) string
	Exchange(context.Context, string, string) (DiscordUser, error)
}
type DiscordClient struct {
	ID, Secret, Redirect string
	Client               *http.Client
}

func (d DiscordClient) Authorization(state, challenge string) string {
	return "https://discord.com/oauth2/authorize?" + url.Values{"client_id": {d.ID}, "redirect_uri": {d.Redirect}, "response_type": {"code"}, "scope": {"identify"}, "state": {state}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}}.Encode()
}
func (d DiscordClient) Exchange(ctx context.Context, code, verifier string) (DiscordUser, error) {
	var user DiscordUser
	form := url.Values{"client_id": {d.ID}, "client_secret": {d.Secret}, "grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {d.Redirect}, "code_verifier": {verifier}}
	req, e := http.NewRequestWithContext(ctx, "POST", "https://discord.com/api/oauth2/token", strings.NewReader(form.Encode()))
	if e != nil {
		return user, e
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r, e := d.Client.Do(req)
	if e != nil {
		return user, e
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return user, errors.New("Discord exchange failed")
	}
	var response struct {
		Access string `json:"access_token"`
	}
	if e = json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&response); e != nil || response.Access == "" {
		return user, errors.New("invalid Discord response")
	}
	req, e = http.NewRequestWithContext(ctx, "GET", "https://discord.com/api/users/@me", nil)
	if e != nil {
		return user, e
	}
	req.Header.Set("Authorization", "Bearer "+response.Access)
	r2, e := d.Client.Do(req)
	if e != nil {
		return user, e
	}
	defer r2.Body.Close()
	if r2.StatusCode != 200 {
		return user, errors.New("Discord identity failed")
	}
	e = json.NewDecoder(io.LimitReader(r2.Body, 64<<10)).Decode(&user)
	if !validActor(user.ID) {
		return user, errors.New("invalid Discord identity")
	}
	return user, e
}

type Public struct {
	Log         *slog.Logger
	Service     *Service
	Discord     Discord
	PhotoClient *http.Client
}

// Static HTML is served by Caddy/CDN; this listener only handles data and redirects.
func (p Public) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	tracked := &statusWriter{ResponseWriter: w, status: 200}
	w = tracked
	started := time.Now()
	defer func() {
		if p.Log != nil {
			route := "unmatched"
			switch r.URL.Path {
			case "/web/fight-club", "/web-api/fight-club", "/web-api/fight-club/claim", "/web/login", "/web/account", "/web/return", "/oauth/discord/start", "/oauth/discord/callback", "/web-api/me", "/web-api/country", "/web-api/complete", "/web-api/link", "/web-api/delete", "/web-api/cancel-deletion", "/web-api/export", "/web-api/export/redeem", "/web-api/logout", "/web-api/support", "/web-api/contact", "/contact", "/exports/signing-key", "/support":
				route = r.URL.Path
			}
			if strings.HasPrefix(r.URL.Path, "/profiles/") {
				route = "/profiles/:photo"
			}
			p.Log.Info("browser_request", "route", route, "method", r.Method, "status", tracked.status, "duration_ms", time.Since(started).Milliseconds())
		}
	}()

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if strings.HasPrefix(r.URL.Path, "/web/") || strings.HasPrefix(r.URL.Path, "/web-api/") || strings.HasPrefix(r.URL.Path, "/oauth/") {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	}
	if r.URL.Path == "/web/fight-club" || r.URL.Path == "/web-api/fight-club" || r.URL.Path == "/web-api/fight-club/claim" {
		p.Service.event(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/web-api/") {
		p.browserAPI(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/profiles/") {
		p.Service.ServePhoto(w, r)
		return
	}
	if r.Method != "GET" {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(405)
		return
	}
	switch r.URL.Path {
	case "/exports/signing-key":
		if p.Service.ExportSigner == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/x-pem-file")
		_, _ = w.Write(p.Service.ExportSigner.PublicPEM())
	case "/web/return":
		p.returnAccount(w, r)
	case "/contact":
		http.Redirect(w, r, p.Service.PublicURL+webpages.Page(r.URL.Query().Get("lang"), "contact"), http.StatusSeeOther)
	case "/support":
		target := webpages.Page(r.URL.Query().Get("lang"), "support")
		if p.browserOrigin(r) != p.Service.PublicURL {
			target = p.Service.PublicURL + target
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	case "/web/login":
		target := webpages.Page(r.URL.Query().Get("lang"), "login")
		if p.Service.loginOrigin() != p.Service.PublicURL {
			target = p.Service.loginOrigin() + target
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	case "/web/account":
		p.openAccount(w, r)
	case "/oauth/discord/start":
		p.start(w, r)
	case "/oauth/discord/callback":
		p.callback(w, r)
	default:
		http.NotFound(w, r)
	}
}

func webFailure(w http.ResponseWriter, r *http.Request, reason string, locale ...string) {
	observability.Outcome(r.Context(), "failure")
	if reason == "cancelled" {
		observability.Outcome(r.Context(), "cancelled")
	}
	lang := r.URL.Query().Get("lang")
	if len(locale) > 0 {
		lang = locale[0]
	}
	http.Redirect(w, r, webpages.Page(lang, "complete")+"#"+reason, http.StatusSeeOther)
}

func (p Public) start(w http.ResponseWriter, r *http.Request) {
	if p.Service.loginOrigin() != p.Service.PublicURL && p.browserOrigin(r) != p.Service.loginOrigin() {
		http.Redirect(w, r, p.Service.loginOrigin()+r.URL.RequestURI(), http.StatusSeeOther)
		return
	}
	p.beginOAuth(w, r, Attempt{Locale: webpages.Locale(r.URL.Query().Get("lang"))})
}
func (p Public) beginOAuth(w http.ResponseWriter, r *http.Request, initial Attempt) {
	state, e := token()
	if e != nil {
		http.Error(w, "Unavailable", 503)
		return
	}
	browser, e := token()
	if e != nil {
		http.Error(w, "Unavailable", 503)
		return
	}
	verifier, e := token()
	if e != nil {
		http.Error(w, "Unavailable", 503)
		return
	}
	a := initial
	a.Expires = p.Service.now().Add(10 * time.Minute)
	a.Browser = digest(browser)
	a.Verifier = verifier
	link := r.URL.Query().Get("web_token")
	e = p.Service.change(r.Context(), func(st *State, _ *sql.Tx) error {
		for k, pending := range st.Attempts {
			if !p.Service.now().Before(pending.Expires) {
				delete(st.Attempts, k)
			}
		}
		if len(st.Attempts) >= 1000 {
			return errors.New("too many pending logins")
		}
		if link != "" {
			ticket, ok := st.Attempts["link:"+digest(link)]
			if !ok || !p.Service.now().Before(ticket.Expires) {
				return errors.New("invalid link ticket")
			}
			a.WebAlias = ticket.WebAlias
			if a.Expires.After(ticket.Expires) {
				a.Expires = ticket.Expires
			}
			a.LinkPVID = ticket.LinkPVID
			a.LinkEpoch = ticket.LinkEpoch
			a.ReturnBrowser = ticket.ReturnBrowser
			a.Locale = webpages.Locale(ticket.Locale)
			delete(st.Attempts, "link:"+digest(link))
		}
		st.Attempts[digest(state)] = a
		return nil
	})
	if e != nil {
		webFailure(w, r, "unavailable")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "pv_oauth_" + digest(state)[:16], Value: browser, Path: "/oauth/discord/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: 600})
	http.Redirect(w, r, p.Discord.Authorization(state, digest(verifier)), http.StatusFound)
}
func (p Public) callback(w http.ResponseWriter, r *http.Request) {
	if p.Service.loginOrigin() != p.Service.PublicURL && p.browserOrigin(r) != p.Service.loginOrigin() {
		webFailure(w, r, "unavailable")
		return
	}
	observability.Operation(r.Context(), "discord_login")
	state := r.URL.Query().Get("state")
	cookie, e := r.Cookie("pv_oauth_" + digest(state)[:16])
	if e != nil {
		webFailure(w, r, "unavailable")
		return
	}
	var a Attempt
	e = p.Service.change(r.Context(), func(st *State, _ *sql.Tx) error {
		var ok bool
		a, ok = st.Attempts[digest(state)]
		if !ok || !p.Service.now().Before(a.Expires) || a.Browser != digest(cookie.Value) {
			return errors.New("invalid state")
		}
		delete(st.Attempts, digest(state))
		return nil
	})
	if e != nil {
		webFailure(w, r, "unavailable", a.Locale)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookie.Name, Value: "", Path: "/oauth/discord/", Secure: true, HttpOnly: true, MaxAge: -1, SameSite: http.SameSiteLaxMode})
	if a.LinkPVID != 0 {
		observability.Operation(r.Context(), "discord_link")
	}
	if r.URL.Query().Get("error") != "" {
		webFailure(w, r, "cancelled", a.Locale)
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" || len(code) > 4096 {
		webFailure(w, r, "unavailable", a.Locale)
		return
	}
	user, e := p.Discord.Exchange(r.Context(), code, a.Verifier)
	if e != nil {
		webFailure(w, r, "unavailable", a.Locale)
		return
	}
	identity, e := p.Service.Complete(r.Context(), a, user)
	if e != nil {
		webFailure(w, r, "unavailable", a.Locale)
		return
	}
	// Image failure never prevents account access; an explicit Natara refresh can retry.
	if p.PhotoClient != nil && identity.Initial {
		_ = p.Service.RefreshPhoto(r.Context(), user.ID, user.Avatar, p.PhotoClient)
	}
	payload := map[string]any{"result_code": 1, "action_type": 1, "ret_data": map[string]any{"sns_type": 0, "pvid": identity.PVID, "vs_token": identity.Token, "email": "", "sns_id": user.ID, "sns_email": ""}}
	// My Info only closes the WebView. The installation keeps its existing login.
	if a.LinkPVID != 0 {
		payload = map[string]any{"result_code": 1, "action_type": 0, "ret_data": map[string]any{}}
	}
	if a.LinkPVID != 0 && p.Service.loginOrigin() != p.Service.PublicURL {
		p.finishLinkedHandoff(w, r, a, identity.PVID, payload)
		return
	}
	if e = p.newBrowserSession(w, r, identity.PVID, payload, a.Locale, a.ReturnBrowser); e != nil {
		webFailure(w, r, "unavailable", a.Locale)
		return
	}
	observability.Outcome(r.Context(), "success")
	target := webpages.Page(a.Locale, "complete")
	if a.LinkPVID != 0 {
		target += "#linked"
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// Complete creates/links atomically, with an exclusive Discord identity and a
// current credential epoch for guest linking. A Discord ID alone never adopts
// an existing PVID; a short-lived ticket must prove current game credentials.
func (s *Service) Complete(ctx context.Context, a Attempt, user DiscordUser) (Identity, error) {
	var result Identity
	var firstLink bool
	if !validActor(user.ID) {
		return result, errors.New("invalid identity")
	}
	e := s.change(ctx, func(st *State, tx *sql.Tx) error {
		for _, request := range st.Requests {
			if request.Owner == user.ID && request.Kind == "deletion" && request.PVStatus == "pending" {
				return errors.New("account deletion pending")
			}
		}
		v, exists := st.Links[user.ID]
		firstLink = !exists
		if a.LinkPVID != 0 {
			if a.WebAlias != "" {
				g, e := s.checkWeb(ctx, tx, st, a.WebAlias)
				if e != nil || g.PVID != a.LinkPVID || !s.now().Before(g.ElevatedUntil) {
					return errBrowserAuth
				}
			}
			if exists && v.PVID != a.LinkPVID {
				return errors.New("already linked")
			}
			for discord, other := range st.Links {
				if other.PVID == a.LinkPVID && discord != user.ID {
					return errors.New("already linked")
				}
			}
			var epoch int64
			if e := tx.QueryRowContext(ctx, "SELECT credential_epoch FROM accounts WHERE pvid=?", a.LinkPVID).Scan(&epoch); e != nil || epoch != a.LinkEpoch {
				return errors.New("stale link")
			}
			v.PVID = a.LinkPVID
		} else if !exists {
			for i := 0; i < 16; i++ {
				var b [4]byte
				if _, e := rand.Read(b[:]); e != nil {
					return e
				}
				id := binary.BigEndian.Uint32(b[:])
				if id == 0 {
					continue
				}
				reservation, e := tx.ExecContext(ctx, "INSERT OR IGNORE INTO reserved_pvids VALUES(?)", id)
				if e != nil {
					return e
				}
				n, e := reservation.RowsAffected()
				if e != nil {
					return e
				}
				if n != 1 {
					continue
				}
				// Reserved-but-deleted IDs must never be reused; only a new reservation may proceed.
				v.PVID = id
				break
			}
			if v.PVID == 0 {
				return errors.New("id allocation failed")
			}
			raw := make([]byte, 32)
			if _, e := rand.Read(raw); e != nil {
				return e
			}
			credential := base64.StdEncoding.EncodeToString(raw)
			h := sha256.Sum256([]byte(credential))
			// OAuth creates the identity only. Native login issues its first game OTP.
			if _, e := tx.ExecContext(ctx, "INSERT INTO accounts(pvid,app_code,nickname,created_at,vs_hash,otp_cipher) VALUES(?,?,?,?,?,X'')", v.PVID, s.AccountsApp(), "Player"+strconv.FormatUint(uint64(v.PVID), 10), s.now().Unix(), h[:]); e != nil {
				return e
			}
			if e := s.Store.RegisterNicknameTx(ctx, tx, v.PVID, "Player"+strconv.FormatUint(uint64(v.PVID), 10)); e != nil {
				return e
			}
			if _, e := tx.ExecContext(ctx, "INSERT INTO account_coverage VALUES(?,?)", v.PVID, s.now().Unix()); e != nil {
				return e
			}
			v.StoredToken = credential
		}
		var frozen bool
		var resume sql.NullInt64
		if e := tx.QueryRowContext(ctx, "SELECT frozen,resume_at FROM accounts WHERE pvid=?", v.PVID).Scan(&frozen, &resume); e != nil {
			return e
		}
		if frozen && (!resume.Valid || s.now().Unix() < resume.Int64) {
			return accounts.ErrFrozen
		}
		// A link proves ownership without signing in. Keep the guest hash and
		// live sessions until the first Discord sign-in or explicit revocation.
		if a.LinkPVID == 0 && v.StoredToken == "" {
			raw := make([]byte, 32)
			if _, e := rand.Read(raw); e != nil {
				return e
			}
			v.StoredToken = base64.StdEncoding.EncodeToString(raw)
			h := sha256.Sum256([]byte(v.StoredToken))
			if e := s.Store.SetCredentials(ctx, tx, v.PVID, h[:]); e != nil {
				return e
			}
		}
		initial := v.LinkedAt.IsZero()
		if initial {
			v.LinkedAt = s.now()
		}
		if name := user.GlobalName; validDisplayName(name) {
			v.DiscordName = name
		} else if validDisplayName(user.Username) {
			v.DiscordName = user.Username
		}
		v.DiscordID = user.ID
		v.DiscordDiscriminator = user.Discriminator
		if initial {
			v.AvatarHash = user.Avatar
		}
		st.Links[user.ID] = v
		result = v
		result.Initial = initial
		if a.LinkPVID == 0 {
			result.Token = v.StoredToken
		}
		result.StoredToken = ""
		return nil
	})
	// Count a committed link even if the subsequent browser handoff fails.
	// A guest already had an account before entering this transaction.
	if e == nil && firstLink {
		observability.DiscordLinked(ctx)
		if a.LinkPVID == 0 {
			observability.AccountCreated(ctx)
		}
	}
	return result, e
}
func (s *Service) AccountsApp() string {
	if s.AppCode != "" {
		return s.AppCode
	}
	return "_SR"
}

// WebToken implements the existing authenticated get_token logical backend.
// Transport launches are distinct from single-use Discord link tickets.
func (s *Service) WebToken(ctx context.Context, id uint32, otp string) (string, error) {
	t, e := token()
	if e != nil {
		return "", e
	}
	e = s.change(ctx, func(st *State, tx *sql.Tx) error {
		epoch, e := s.Store.VerifyOTPTx(ctx, tx, s.requestApp(ctx), id, otp, s.now())
		if e != nil {
			return e
		}
		if s.Web.Enabled {
			return s.issueWeb(ctx, tx, st, digest(t), id, epoch)
		}
		st.Attempts["link:"+digest(t)] = Attempt{LinkPVID: id, LinkEpoch: epoch, Expires: s.now().Add(10 * time.Minute)}
		return nil
	})
	return t, e
}
