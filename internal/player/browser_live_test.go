// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Opt-in integration check: a test-owned HTTPS server and Chromium exercise
// the real SQLite service/cookies. Static file serving here is test scaffolding,
// not part of the production PV listener (Caddy/CDN owns that responsibility).
type liveBrowserDiscord struct {
	*fakeDiscord
	origin string
}

func (d *liveBrowserDiscord) Authorization(state, challenge string) string {
	return d.origin + "/oauth/test-provider?state=" + url.QueryEscape(state)
}

func TestStaticPagesWithLiveBrowser(t *testing.T) {
	if os.Getenv("PV_BROWSER_TEST") != "1" {
		t.Skip("set PV_BROWSER_TEST=1 and install optional web test tooling")
	}
	s := fixture(t)
	if e := s.ConfigureWeb(func(string) string { return "" }); e != nil {
		t.Fatal(e)
	}
	provider := &liveBrowserDiscord{fakeDiscord: &fakeDiscord{}}
	p := Public{Service: s, Discord: provider}
	root, err := filepath.Abs("../../web/site")
	if err != nil {
		t.Fatal(err)
	}
	files := http.FileServer(http.Dir(root))
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/test-provider" {
			http.Redirect(w, r, "/oauth/discord/callback?code=valid&state="+url.QueryEscape(r.URL.Query().Get("state")), 302)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/web/") || strings.HasPrefix(r.URL.Path, "/web-api/") || strings.HasPrefix(r.URL.Path, "/oauth/") {
			p.ServeHTTP(w, r)
			return
		}
		files.ServeHTTP(w, r)
	}))
	defer server.Close()
	s.PublicURL = server.URL
	provider.origin = server.URL
	guest, err := s.Accounts.Register(context.Background(), "_SR")
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.WebToken(context.Background(), guest.Account.PVID, guest.OTP)
	if err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("../../tools/test_web_live.cjs")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", script)
	cmd.Env = append(os.Environ(), "WEB_LIVE_ORIGIN="+server.URL, "WEB_LIVE_TICKET="+ticket, "WEB_LIVE_PVID="+strconv.FormatUint(uint64(guest.Account.PVID), 10))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("HTTPS browser integration: %v\n%s", err, output)
	} else {
		t.Log(string(output))
	}
}
