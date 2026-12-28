// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/webpages"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"
)

func (s *Service) loginOrigin() string {
	if s.LoginURL != "" {
		return s.LoginURL
	}
	return s.PublicURL
}

// The gateway supplies the original, approved public Host. Forwarded headers are
// not trusted by this application, and no arbitrary request origin is reflected.
func (p Public) browserOrigin(r *http.Request) string {
	u, _ := url.Parse(p.Service.loginOrigin())
	if u != nil && r.Host == u.Host {
		return p.Service.loginOrigin()
	}
	return p.Service.PublicURL
}

// Return capabilities are short lived and bound to the original host-only guest
// cookie. They cannot be used to log a different browser into someone else's
// account. The callback never broadens cookie scope to the parent domain.
func (p Public) finishLinkedHandoff(w http.ResponseWriter, r *http.Request, a Attempt, id uint32, payload any) {
	ticket, err := token()
	if err != nil || a.ReturnBrowser == "" {
		webFailure(w, r, "unavailable", a.Locale)
		return
	}
	err = p.Service.change(r.Context(), func(st *State, tx *sql.Tx) error {
		var epoch int64
		if err := tx.QueryRowContext(r.Context(), "SELECT credential_epoch FROM accounts WHERE pvid=?", id).Scan(&epoch); err != nil {
			return err
		}
		completion, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		st.Attempts["return:"+digest(ticket)] = Attempt{LinkPVID: id, LinkEpoch: epoch, ReturnBrowser: a.ReturnBrowser, Completion: completion, Locale: a.Locale, Expires: p.Service.now().Add(time.Minute)}
		return nil
	})
	if err != nil {
		webFailure(w, r, "unavailable", a.Locale)
		return
	}
	http.Redirect(w, r, p.Service.PublicURL+"/web/return?ticket="+ticket, http.StatusSeeOther)
}

func (p Public) returnAccount(w http.ResponseWriter, r *http.Request) {
	if p.browserOrigin(r) != p.Service.PublicURL {
		http.NotFound(w, r)
		return
	}
	values := r.URL.Query()["ticket"]
	cookie, err := r.Cookie(browserCookie)
	if err != nil || len(values) != 1 || len(values[0]) != 43 || len(cookie.Value) != 43 {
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
	var locale string
	err = p.browserChange(r.Context(), func(st *State, tx *sql.Tx, b *browserState) error {
		key := "return:" + digest(values[0])
		a, ok := st.Attempts[key]
		if !ok || !p.Service.now().Before(a.Expires) || a.ReturnBrowser != digest(cookie.Value) || len(a.Completion) == 0 {
			return errors.New("invalid browser return")
		}
		if err := browserEpoch(r.Context(), tx, a.LinkPVID, a.LinkEpoch, p.Service.now()); err != nil {
			return err
		}
		if err := p.putBrowser(r.Context(), tx, b, a.LinkPVID, a.Completion, raw, csrf, a.Locale, p.Service.PublicURL); err != nil {
			return err
		}
		delete(st.Attempts, key)
		delete(b.Sessions, digest(cookie.Value))
		locale = a.Locale
		return nil
	})
	if err != nil {
		webFailure(w, r, "expired")
		return
	}
	setBrowserCookie(w, raw, p.Service.Web.Enabled)
	http.Redirect(w, r, webpages.Page(locale, "complete")+"#linked", http.StatusSeeOther)
}
