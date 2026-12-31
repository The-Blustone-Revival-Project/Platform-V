// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

func (s *Service) configureEvent(get func(string) string) error {
	endpoint, key, world := get("FIGHT_EVENT_URL"), get("FIGHT_EVENT_KEY"), get("FIGHT_EVENT_WORLD")
	if endpoint == "" && key == "" && world == "" {
		return nil
	}
	u, e := url.Parse(endpoint)
	id, err := strconv.ParseInt(world, 10, 32)
	if !s.Web.Enabled || e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "/internal/event" || u.RawQuery != "" || u.Fragment != "" || len(key) < 32 || err != nil || id <= 0 {
		return errors.New("invalid Fight Club event settings")
	}
	s.Web.EventURL, s.Web.EventKey, s.Web.EventWorld = endpoint, key, int32(id)
	return nil
}

// Separate from the account browser session. Only the device-bound adapter
// grant can launch this page. Recheck login and revocation even on repeat visits.
func (s *Service) event(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	alias := webAlias(ctx)
	if !s.Web.Enabled || s.Web.EventURL == "" || alias == "" {
		w.WriteHeader(403)
		return
	}
	open := r.URL.Path == "/web/fight-club"
	claim := r.URL.Path == "/web-api/fight-club/claim"
	cookie := digest("fight-club-cookie/" + alias)
	csrf := digest("fight-club-csrf/" + alias)
	var input struct {
		Wins int `json:"wins"`
	}
	if !open {
		c, e := r.Cookie("__Host-pv_event")
		if e != nil || c.Value != cookie {
			w.WriteHeader(401)
			return
		}
		if r.URL.RawQuery != "" {
			w.WriteHeader(400)
			return
		}
	}
	if claim {
		if r.Method != "POST" || r.Header.Get("Origin") != s.PublicURL || r.Header.Get("X-CSRF-Token") != csrf {
			w.WriteHeader(403)
			return
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128))
		d.DisallowUnknownFields()
		if d.Decode(&input) != nil || d.Decode(new(any)) != io.EOF || input.Wins <= 0 {
			w.WriteHeader(400)
			return
		}
	} else if r.Method != "GET" {
		w.WriteHeader(405)
		return
	}
	var g webLogin
	var b recordBody
	err := s.change(ctx, func(st *State, tx *sql.Tx) error {
		var e error
		g, e = s.checkWeb(ctx, tx, st, alias)
		if e != nil || open {
			return e
		}
		var body []byte
		if e = tx.QueryRowContext(ctx, "SELECT body FROM world_records WHERE pvid=? AND server_id=?", g.PVID, s.Web.EventWorld).Scan(&body); e != nil {
			return e
		}
		return json.Unmarshal(body, &b)
	})
	if err != nil {
		switch {
		case errors.Is(err, errBrowserAuth):
			w.WriteHeader(401)
		case errors.Is(err, sql.ErrNoRows):
			w.WriteHeader(409)
		default:
			w.WriteHeader(503)
		}
		return
	}
	if open {
		http.SetCookie(w, &http.Cookie{Name: "__Host-pv_event", Value: cookie, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, Expires: g.Expires})
		http.Redirect(w, r, "/events/fight-club/", 303)
		return
	}
	body, _ := json.Marshal(map[string]any{"pvid": g.PVID, "world": s.Web.EventWorld, "total": b.Lifetime.Counts["club_attack_wins"], "claim": input.Wins})
	req, e := http.NewRequestWithContext(ctx, "POST", s.Web.EventURL, bytes.NewReader(body))
	if e != nil {
		w.WriteHeader(503)
		return
	}
	req.Header.Set("Authorization", "Bearer "+s.Web.EventKey)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		w.WriteHeader(503)
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		switch res.StatusCode {
		case 409, 410, 422:
			w.WriteHeader(res.StatusCode)
		default:
			w.WriteHeader(503)
		}
		return
	}
	var out map[string]any
	if json.NewDecoder(io.LimitReader(res.Body, 16384)).Decode(&out) != nil || out == nil {
		w.WriteHeader(502)
		return
	}
	out["csrf_token"] = csrf
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}
