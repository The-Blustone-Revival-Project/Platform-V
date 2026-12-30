// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/registry"
	"blustone-platformv/internal/storage"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) *Service {
	t.Helper()
	store, e := storage.Open(filepath.Join(t.TempDir(), "accounts.db"), bytes.Repeat([]byte{7}, 32))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { store.Close() })
	now := time.Now().UTC().Truncate(time.Second)
	reg, e := registry.Open(filepath.Join(t.TempDir(), "registry.db"), []string{"1001"})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { reg.Close() })
	s := &Service{Store: store, Accounts: accounts.Service{Repo: store, Now: func() time.Time { return now }}, Registry: &registry.Service{Repo: reg}, PublicURL: "https://accounts.example", PhotoDir: t.TempDir(), SupportContact: "mailto:support@example.invalid", Now: func() time.Time { return now }}
	s.ExportSigner, _ = exportSigner(t)
	return s
}
func link(t *testing.T, s *Service, actor string) Identity {
	t.Helper()
	v, e := s.Complete(context.Background(), Attempt{}, DiscordUser{ID: actor})
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func command(t *testing.T, s *Service, actor, key string, fn func(*State, *sql.Tx) (any, error)) json.RawMessage {
	t.Helper()
	b, _, e := s.Command(context.Background(), actor, key, key, fn)
	if e != nil {
		t.Fatal(e)
	}
	return b
}

func TestFreezePreservesVSRevokesOTPAndResumes(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	v := link(t, s, "2001")
	login, e := s.Accounts.Authenticate(accounts.WithServerSelection(ctx, 4), "_SR", v.PVID, v.Token)
	if e != nil {
		t.Fatal(e)
	}
	// The client may replace an in-memory OTP with a deliberately unusable,
	// nonempty marker. It is never an account-service-issued credential.
	const invalidOTP = "PV-FROZEN-NO-OTP"
	if e = s.Accounts.ValidateOTP(ctx, "_SR", v.PVID, login.OTP); e != nil {
		t.Fatal("positive-control OTP rejected", e)
	}
	if e = s.Accounts.ValidateOTP(ctx, "_SR", v.PVID, invalidOTP); !errors.Is(e, accounts.ErrCredentials) {
		t.Fatal("placeholder accepted before freeze", e)
	}
	now := s.now()
	resume := now.Add(time.Hour)
	command(t, s, "1001", "freeze", func(_ *State, tx *sql.Tx) (any, error) { return nil, s.Freeze(ctx, tx, v.PVID, true, &resume) })
	if _, e = s.Accounts.Authenticate(ctx, "_SR", v.PVID, "wrong"); !errors.Is(e, accounts.ErrCredentials) {
		t.Fatal("freeze bypassed credential verification", e)
	}
	if _, e = s.Accounts.Authenticate(ctx, "_SR", v.PVID, v.Token); !errors.Is(e, accounts.ErrFrozen) {
		t.Fatal(e)
	}
	if e = s.Accounts.ValidateOTP(ctx, "_SR", v.PVID, login.OTP); !errors.Is(e, accounts.ErrFrozen) {
		t.Fatal(e)
	}
	if e = s.Accounts.ValidateOTP(ctx, "_SR", v.PVID, invalidOTP); !errors.Is(e, accounts.ErrFrozen) {
		t.Fatal("placeholder accepted while frozen", e)
	}
	later := resume.Add(time.Second)
	s.Now = func() time.Time { return later }
	s.Accounts.Now = s.Now
	if e = s.Accounts.ValidateOTP(ctx, "_SR", v.PVID, login.OTP); !errors.Is(e, accounts.ErrCredentials) {
		t.Fatal("old OTP revived", e)
	}
	if e = s.Accounts.ValidateOTP(ctx, "_SR", v.PVID, invalidOTP); !errors.Is(e, accounts.ErrCredentials) {
		t.Fatal("placeholder accepted after freeze ended", e)
	}
	fresh, e := s.Accounts.Authenticate(ctx, "_SR", v.PVID, v.Token)
	if e != nil || fresh.OTP == login.OTP {
		t.Fatal(e)
	}
	if e = s.Accounts.ValidateOTP(ctx, "_SR", v.PVID, fresh.OTP); e != nil {
		t.Fatal("fresh OTP rejected after resume", e)
	}
}
func TestSignOutAllAfterGuestLink(t *testing.T) {
	s := fixture(t)
	ctx := accounts.WithServerSelection(context.Background(), 9)
	guest, err := s.Accounts.Register(ctx, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	id := guest.Account.PVID
	if _, err = s.Complete(ctx, Attempt{LinkPVID: id}, DiscordUser{ID: "2001"}); err != nil {
		t.Fatal(err)
	}
	if err = s.change(ctx, func(st *State, tx *sql.Tx) error {
		return s.Revoke(ctx, tx, st, "2001")
	}); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(s.Accounts.ValidateLogin(ctx, "_SR", id, guest.VSToken), accounts.ErrCredentials) {
		t.Fatal("guest access survived sign-out-all")
	}
	if _, err = s.WebToken(ctx, id, guest.OTP); err == nil {
		t.Fatal("guest OTP survived sign-out-all")
	}
	v, err := s.Complete(ctx, Attempt{}, DiscordUser{ID: "2001"})
	if err != nil || v.PVID != id || s.Accounts.ValidateLogin(ctx, "_SR", id, v.Token) != nil {
		t.Fatal("Discord recovery failed after sign-out-all", err)
	}
}

func TestGuestLinkRequiresLiveOTPAndKeepsPVIDHistory(t *testing.T) {
	s := fixture(t)
	ctx := accounts.WithServerSelection(context.Background(), 9)
	guest, e := s.Accounts.Register(ctx, "_SR")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.WebToken(ctx, guest.Account.PVID, "wrong"); e == nil {
		t.Fatal("bad OTP accepted")
	}
	ticket, e := s.WebToken(ctx, guest.Account.PVID, guest.OTP)
	if e != nil {
		t.Fatal(e)
	}
	var a Attempt
	_ = s.change(ctx, func(st *State, _ *sql.Tx) error { a = st.Attempts["link:"+digest(ticket)]; return nil })
	v, e := s.Complete(ctx, a, DiscordUser{ID: "2001"})
	if e != nil || v.PVID != guest.Account.PVID {
		t.Fatal(v, e)
	}
	if v.Token != "" || s.Accounts.ValidateLogin(ctx, "_SR", v.PVID, guest.VSToken) != nil {
		t.Fatal("link must preserve guest access and return no credential")
	}
	v, e = s.Complete(ctx, Attempt{}, DiscordUser{ID: "2001"})
	if e != nil || v.PVID != guest.Account.PVID || v.Token == "" {
		t.Fatal("first Discord sign-in must issue a credential for the original account", e)
	}
	if _, e = s.Accounts.Authenticate(ctx, "_SR", v.PVID, guest.VSToken); !errors.Is(e, accounts.ErrCredentials) {
		t.Fatal("old guest credential survived Discord sign-in", e)
	}
	if _, e = s.Accounts.Authenticate(ctx, "_SR", v.PVID, v.Token); e != nil {
		t.Fatal(e)
	}
	_ = s.change(ctx, func(_ *State, tx *sql.Tx) error {
		history, e := visits(ctx, tx, v.PVID)
		if e != nil || len(history) != 1 || history[0].ServerID != 9 {
			t.Fatal(history, e)
		}
		return nil
	})
	if _, e = s.Complete(ctx, a, DiscordUser{ID: "2002"}); e == nil {
		t.Fatal("second Discord adopted linked guest")
	}
}
func TestRevocationDurableReceiptAndFreezeRace(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	v := link(t, s, "2001")
	before, e := s.Accounts.Authenticate(ctx, "_SR", v.PVID, v.Token)
	if e != nil {
		t.Fatal(e)
	}
	record, _ := s.Store.Lookup(ctx, v.PVID)
	fn := func(st *State, tx *sql.Tx) (any, error) {
		return map[string]bool{"revoked": true}, s.Revoke(ctx, tx, st, "2001")
	}
	_, replayed, e := s.Command(ctx, "2001", "key", "revoke", fn)
	if e != nil || replayed {
		t.Fatal(e)
	}
	_, replayed, e = s.Command(ctx, "2001", "key", "revoke", fn)
	if e != nil || !replayed {
		t.Fatal(e)
	}
	if _, _, e = s.Command(ctx, "2001", "key", "other", fn); e == nil {
		t.Fatal("conflicting retry")
	}
	if _, e = s.Accounts.Authenticate(ctx, "_SR", v.PVID, v.Token); !errors.Is(e, accounts.ErrCredentials) {
		t.Fatal(e)
	}
	if e = s.Accounts.ValidateOTP(ctx, "_SR", v.PVID, before.OTP); !errors.Is(e, accounts.ErrCredentials) {
		t.Fatal(e)
	}
	if e = s.Store.RotateOTP(ctx, record); !errors.Is(e, accounts.ErrCredentials) {
		t.Fatal("stale login overwrote revoke", e)
	}
	latest, e := s.Complete(ctx, Attempt{}, DiscordUser{ID: "2001"})
	if e != nil || latest.Token == v.Token {
		t.Fatal(e)
	}
}

type fakeDiscord struct{ calls int }

func (f *fakeDiscord) Authorization(state, challenge string) string {
	return "https://discord.test/authorize?" + url.Values{"state": {state}, "challenge": {challenge}}.Encode()
}
func (f *fakeDiscord) Exchange(_ context.Context, code, verifier string) (DiscordUser, error) {
	f.calls++
	if code != "valid" || len(verifier) < 40 {
		return DiscordUser{}, errors.New("bad exchange")
	}
	return DiscordUser{ID: "2001"}, nil
}
func TestOAuthBrowserStateAndOneUseCallback(t *testing.T) {
	s := fixture(t)
	discord := &fakeDiscord{}
	h := Public{Service: s, Discord: discord}
	start := httptest.NewRecorder()
	h.ServeHTTP(start, httptest.NewRequest("GET", "https://accounts.example/oauth/discord/start", nil))
	if start.Code != 302 {
		t.Fatal(start.Code)
	}
	u, _ := url.Parse(start.Header().Get("Location"))
	state := u.Query().Get("state")
	cookies := start.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly {
		t.Fatal(cookies)
	}
	callback := func(cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "https://accounts.example/oauth/discord/callback?code=valid&state="+state, nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	bad := callback(nil)
	if discord.calls != 0 || bad.Code != 303 || bad.Header().Get("Location") != "/en/complete.html#unavailable" {
		t.Fatal("missing cookie accepted")
	}
	good := callback(cookies[0])
	if discord.calls != 1 || good.Code != 303 || good.Header().Get("Location") != "/en/complete.html" || len(good.Result().Cookies()) != 2 {
		t.Fatal(good.Body.String())
	}
	_ = callback(cookies[0])
	if discord.calls != 1 {
		t.Fatal("state replay exchanged twice")
	}
	v, e := s.Linked(context.Background(), "2001")
	if e != nil || v.PVID == 0 {
		t.Fatal(e)
	}
}

func TestPVOnlyExportDeleteAndIDReservation(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	v := link(t, s, "2001")
	_, e := s.Accounts.Authenticate(accounts.WithServerSelection(ctx, 4), "_SR", v.PVID, v.Token)
	if e != nil {
		t.Fatal(e)
	}
	servers := registry.State{Servers: map[int32]registry.Server{4: {ID: 4, Disabled: true, Fields: registry.Fields{}}}}
	var export Request
	command(t, s, "2001", "export", func(st *State, tx *sql.Tx) (any, error) {
		var e error
		export, e = s.DataRequest(ctx, tx, st, "2001", "export", 0, servers)
		return cleanRequest(export), e
	})
	if len(export.External) != 0 || strings.Contains(string(export.Export), v.Token) {
		t.Fatal("PV export included external work or credentials")
	}
	var deletion Request
	command(t, s, "2001", "delete", func(st *State, tx *sql.Tx) (any, error) {
		var e error
		deletion, e = s.DataRequest(ctx, tx, st, "2001", "deletion", v.PVID, servers)
		return cleanRequest(deletion), e
	})
	if e = runDeletionJobs(ctx, s); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Store.Lookup(ctx, v.PVID); !errors.Is(e, accounts.ErrNotFound) {
		t.Fatal(e)
	}
	_ = s.change(ctx, func(st *State, tx *sql.Tx) error {
		if len(st.Requests[export.ID].Export) > 0 || st.Requests[deletion.ID].PVStatus != "completed" {
			t.Fatal("PV deletion incomplete")
		}
		var reserved int
		if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM reserved_pvids WHERE pvid=?", v.PVID).Scan(&reserved); e != nil || reserved != 1 {
			t.Fatal("ID reservation lost", e)
		}
		return nil
	})
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestPhotoStaticCopyNewURLAndNoAutomaticRefresh(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	v := link(t, s, "2001")
	var encoded bytes.Buffer
	_ = png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 64, 64)))
	calls := 0
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "cdn.discordapp.com" || !strings.Contains(r.URL.Path, "/2001/") {
			t.Fatal(r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(encoded.Bytes()))}, nil
	})}
	hash := strings.Repeat("a", 32)
	if e := s.RefreshPhoto(ctx, "2001", hash, client); e != nil {
		t.Fatal(e)
	}
	first, _ := s.ProfileURL(ctx, v.PVID)
	other, e := s.Complete(ctx, Attempt{}, DiscordUser{ID: "2001", Avatar: strings.Repeat("b", 32)})
	if e != nil || other.Initial || calls != 1 {
		t.Fatal(e)
	}
	if e = s.RefreshPhoto(ctx, "2001", strings.Repeat("b", 32), client); e != nil {
		t.Fatal(e)
	}
	second, _ := s.ProfileURL(ctx, v.PVID)
	if first == second {
		t.Fatal("photo URL reused")
	}
	if e = s.CleanPhotos(ctx); e != nil {
		t.Fatal(e)
	}
	entries, _ := os.ReadDir(s.PhotoDir)
	if len(entries) != 2 {
		t.Fatal(entries)
	}
}
func trustedRequest(method, path, body, actor string) *http.Request {
	r := httptest.NewRequest(method, "https://internal/internal/natara/v1/players/"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", "test")
	r.Header.Set("X-Discord-User-ID", actor)
	u, _ := url.Parse("spiffe://blustone.local/natara")
	r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{}}}, PeerCertificates: []*x509.Certificate{{URIs: []*url.URL{u}}}}
	return r
}
func TestNataraRejectsUntrustedAndCrossPlayerReads(t *testing.T) {
	s := fixture(t)
	link(t, s, "2001")
	h := Handler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage"}}}
	r := trustedRequest("GET", "me", "", "2001")
	r.TLS = nil
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	r = trustedRequest("GET", "me", "", "2001")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || strings.Contains(w.Body.String(), "credential") {
		t.Fatal(w.Body.String())
	}
	r = trustedRequest("GET", "me", "", "2002")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
}

func TestLinkTicketDiesOnFreezeAndRequestsSurviveRestart(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	guest, e := s.Accounts.Register(accounts.WithServerSelection(ctx, 2), "_SR")
	if e != nil {
		t.Fatal(e)
	}
	ticket, e := s.WebToken(ctx, guest.Account.PVID, guest.OTP)
	if e != nil {
		t.Fatal(e)
	}
	var a Attempt
	_ = s.change(ctx, func(st *State, _ *sql.Tx) error { a = st.Attempts["link:"+digest(ticket)]; return nil })
	command(t, s, "1001", "freeze", func(_ *State, tx *sql.Tx) (any, error) { return nil, s.Freeze(ctx, tx, guest.Account.PVID, true, nil) })
	if _, e = s.Complete(ctx, a, DiscordUser{ID: "2001"}); e == nil {
		t.Fatal("frozen link succeeded")
	}
	if _, e = s.WebToken(ctx, guest.Account.PVID, guest.OTP); e == nil {
		t.Fatal("frozen old OTP accepted")
	}
	// A new service instance reads the encrypted durable receipt and linkage.
	linked := link(t, s, "2002")
	other := *s
	again, e := other.Complete(ctx, Attempt{}, DiscordUser{ID: "2002"})
	if e != nil || again.PVID != linked.PVID || again.Token != linked.Token {
		t.Fatal("durable identity lost", e)
	}
}

func TestPVOnlyExportRetentionWithoutPartnerDispatch(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	v := link(t, s, "2001")
	now := s.now()
	s.Now = func() time.Time { return now }
	_ = s.change(ctx, func(_ *State, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM account_coverage WHERE pvid=?", v.PVID)
		return err
	})
	servers := registry.State{Servers: map[int32]registry.Server{4: {ID: 4, Disabled: true, CreatedAt: now.Add(-time.Hour)}}}
	command(t, s, "2001", "export", func(st *State, tx *sql.Tx) (any, error) {
		r, err := s.DataRequest(ctx, tx, st, "2001", "export", 0, servers)
		if len(r.External) != 0 {
			t.Fatal("partner work created")
		}
		return cleanRequest(r), err
	})
	now = now.Add(31 * 24 * time.Hour)
	if err := s.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	_ = s.change(ctx, func(st *State, _ *sql.Tx) error {
		if len(st.Requests) != 0 || len(st.Receipts) != 0 {
			t.Fatal("retention not applied")
		}
		return nil
	})
}
