// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"
)

type WebPolicy struct {
	EventURL, EventKey          string
	EventWorld                  int32
	Enabled                     bool
	Lifetime, Elevated, Browser time.Duration
}
type webLogin struct {
	PVID                   uint32
	App                    string
	Family                 []byte
	Generation, Epoch      int64
	ElevatedUntil, Expires time.Time
}
type webKey struct{}

func (s *Service) ConfigureWeb(get func(string) string) error {
	bad := errors.New("invalid account lifetime policy")
	s.Web = WebPolicy{Lifetime: 7 * 24 * time.Hour, Elevated: 10 * time.Minute, Browser: 10 * time.Minute}
	s.DeletionGrace = 7 * 24 * time.Hour
	if raw := get("WEB_TRANSPORT_ENABLED"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return bad
		}
		s.Web.Enabled = v
	}
	for k, d := range map[string]*time.Duration{"WEB_LOGIN_TTL": &s.Web.Lifetime, "WEB_ELEVATED_TTL": &s.Web.Elevated, "WEB_BROWSER_TTL": &s.Web.Browser, "ACCOUNT_DELETION_GRACE": &s.DeletionGrace} {
		if val := get(k); val != "" {
			duration, e := time.ParseDuration(val)
			if e != nil || duration%time.Second != 0 || duration < time.Minute || duration > 31*24*time.Hour {
				return bad
			}
			*d = duration
		}
	}
	if s.DeletionGrace%time.Minute != 0 || s.Web.Elevated > s.Web.Lifetime || s.Web.Elevated > time.Hour || s.Web.Browser > time.Hour || s.Web.Browser > s.Web.Lifetime {
		return bad
	}
	return s.configureEvent(get)
}

// Called exclusively by the authenticated platform adapter listener. A header
// presented to the public OAuth listener never supplies an alias.
func (s *Service) ForwardWeb(next http.Handler, w http.ResponseWriter, r *http.Request) {
	values := r.Header.Values("X-Blustone-Web-Session")
	if len(values) != 1 || len(values[0]) != 43 || "https://"+r.Host != s.PublicURL {
		w.WriteHeader(403)
		return
	}
	next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), webKey{}, values[0])))
}
func webAlias(ctx context.Context) string { alias, _ := ctx.Value(webKey{}).(string); return alias }

func (s *Service) issueWeb(ctx context.Context, tx *sql.Tx, st *State, key string, id uint32, epoch int64) error {
	family, ok := accounts.Family(ctx)
	if !ok {
		return accounts.ErrCredentials
	}
	hash := sha256.Sum256(family[:])
	now := s.now()
	g := webLogin{PVID: id, App: s.requestApp(ctx), Family: hash[:], Epoch: epoch, Expires: now.Add(s.Web.Lifetime), ElevatedUntil: now.Add(s.Web.Elevated)}
	if err := tx.QueryRowContext(ctx, "SELECT login_generation FROM game_sessions WHERE pvid=? AND app_code=? AND family_hash=? AND otp_expires_at>?", id, g.App, g.Family, now.Unix()).Scan(&g.Generation); err != nil {
		return accounts.ErrCredentials
	}
	if st.Web == nil {
		st.Web = map[string]webLogin{}
	}
	for k, old := range st.Web {
		if !now.Before(old.Expires) || old.PVID == id && old.App == g.App {
			delete(st.Web, k)
		}
	}
	st.Web[key] = g
	return nil
}
func (s *Service) checkWeb(ctx context.Context, tx *sql.Tx, st *State, key string) (webLogin, error) {
	g, ok := st.Web[key]
	if !ok || !s.now().Before(g.Expires) {
		return g, errBrowserAuth
	}
	var one int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM game_sessions WHERE pvid=? AND app_code=? AND family_hash=? AND login_generation=? AND otp_expires_at>?`, g.PVID, g.App, g.Family, g.Generation, s.now().Unix()).Scan(&one)
	if err != nil || browserEpoch(ctx, tx, g.PVID, g.Epoch, s.now()) != nil {
		return g, errBrowserAuth
	}
	return g, nil
}
