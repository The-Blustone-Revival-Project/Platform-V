// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/pushoptions"
	"blustone-platformv/internal/registry"
	"context"
	"crypto/tls"
	"database/sql"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

const gameActor = "123450987654321012"

func setOptions(t *testing.T, s *Service, id uint32, opts ...pushoptions.Option) {
	t.Helper()
	ctx := context.Background()
	if err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		p, e := pushoptions.Load(ctx, s.Store, tx, id)
		if e != nil {
			return e
		}
		if e = p.Patch(4, opts); e != nil {
			return e
		}
		return p.Save(ctx, s.Store, tx, id)
	}); err != nil {
		t.Fatal(err)
	}
}
func visitWorld(t *testing.T, s *Service, id uint32) {
	if e := s.Store.Transaction(context.Background(), func(tx *sql.Tx) error {
		_, e := tx.Exec("INSERT INTO account_visits(pvid,server_id,first_at,last_at) VALUES(?,?,?,?)", id, 4, s.now().Unix(), s.now().Unix())
		return e
	}); e != nil {
		t.Fatal(e)
	}
}
func submitEvent(t *testing.T, h Validator, id uint32, kind string, want int) {
	t.Helper()
	r := trustedRequest("POST", "", fmt.Sprintf(`{"pvid":%d,"kind":"%s","event_id":"evt1","ttl_seconds":90}`, id, kind), "")
	r.URL.Path = "/internal/accounts/v1/notifications"
	u, _ := url.Parse(testGameIdentity)
	r.TLS.PeerCertificates[0].URIs = []*url.URL{u}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestGameConsent(t *testing.T) {
	s := fixture(t)
	noticeClock(s)
	id := link(t, s, gameActor).PVID
	h := configureTestValidator(t, s, true)
	ctx := context.Background()
	count := func(want int) {
		t.Helper()
		if e := s.noticeChange(ctx, func(st *noticeState, _ *sql.Tx) error {
			if len(st.Events) != want {
				t.Fatalf("got %d want %d", len(st.Events), want)
			}
			return nil
		}); e != nil {
			t.Fatal(e)
		}
	}
	submitEvent(t, h, id, "do_not_disturb", 400)
	submitEvent(t, h, id, "account_suspended", 400)
	submitEvent(t, h, id, "friend_request", 202)
	count(0)
	setOptions(t, s, id, pushoptions.Option{ID: "friend_request", Active: 1})
	submitEvent(t, h, id, "friend_request", 202)
	count(0)
	visitWorld(t, s, id)
	submitEvent(t, h, id, "msg_receive", 202)
	count(0)
	for _, k := range pushoptions.IDs() {
		setOptions(t, s, id, pushoptions.Option{ID: k, Active: 1})
	}
	submitEvent(t, h, id, "friend_request", 202)
	count(0)
	setOptions(t, s, id, pushoptions.Option{ID: "do_not_disturb"})
	for _, k := range pushoptions.IDs() {
		if k != "do_not_disturb" {
			submitEvent(t, h, id, k, 202)
			submitEvent(t, h, id, k, 202)
		}
	}
	count(9)
	rows, e := s.nextNotices(ctx, 1)
	if e != nil || len(rows) != 1 || rows[0].Expires.Sub(rows[0].Created) != 90*time.Second {
		t.Fatal(e, rows)
	}
	d := rows[0]
	if e = s.markPublished(ctx, d.ID); e != nil {
		t.Fatal(e)
	}
	check := func(want bool) {
		t.Helper()
		r, e := s.authorizeNotice(ctx, d.ID)
		if e != nil || r["allowed"] != want {
			t.Fatal(e, r)
		}
	}
	check(true)
	setOptions(t, s, id, pushoptions.Option{ID: "do_not_disturb", Active: 1})
	check(false)
	if rows, e = s.nextNotices(ctx, 20); e != nil || len(rows) != 0 {
		t.Fatal(e, rows)
	}
}
func TestQuietMaintenanceAndAccountException(t *testing.T) {
	s := fixture(t)
	now := noticeClock(s)
	ctx := context.Background()
	who := link(t, s, gameActor)
	noticePrefs(t, s, gameActor, NotificationPreferences{Entry: true, Account: true, Reminders: true, Servers: []int32{4}})
	setOptions(t, s, who.PVID, pushoptions.Option{ID: "do_not_disturb", Active: 1})
	start := now.Add(-time.Minute)
	notificationWorld(t, s, &start)
	if e := s.NotifyEntryDenied(ctx, 4, who.PVID, who.Token); e != nil {
		t.Fatal(e)
	}
	future := now.Add(2 * time.Hour)
	notificationWorld(t, s, &future)
	if e := s.NotificationsTick(ctx); e != nil {
		t.Fatal(e)
	}
	noticeFreeze(t, s, who.PVID)
	if e := s.noticeChange(ctx, func(st *noticeState, _ *sql.Tx) error {
		if len(st.Events) != 1 {
			t.Fatal("quiet events stored")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	rows, e := s.nextNotices(ctx, 10)
	if e != nil || len(rows) != 1 || rows[0].Kind != "account_suspended" {
		t.Fatal(e, rows)
	}
}

// Opt in only with a disposable empty workflow Queue on loopback.
func TestNotificationBrokerChat(t *testing.T) {
	dir := os.Getenv("BLUSTONE_NOTICE_TEST_DIR")
	if dir == "" {
		t.Skip("requires disposable notification broker and Chat")
	}
	temp := t.TempDir()
	s := fixture(t)
	s.Now = func() time.Time { return time.Now().UTC() }
	s.Accounts.Now = s.Now
	id := link(t, s, gameActor).PVID
	visitWorld(t, s, id)
	h := configureTestValidator(t, s, true)
	setOptions(t, s, id, pushoptions.Option{ID: "friend_request", Active: 1})
	sCert, _, _, roots, ca, cert, key := queueTestPKI(t, temp)
	ids := registry.Identities{"spiffe://test/chat": {"notifications"}}
	server := httptest.NewUnstartedServer(NotificationHandler{Service: s, Identities: ids})
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{sCert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}
	server.StartTLS()
	defer server.Close()
	bridge := filepath.Join(temp, "bridge.exe")
	build := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", bridge, "../../cmd/natara-client")
	if b, e := build.CombinedOutput(); e != nil {
		t.Fatal(string(b), e)
	}
	origin := "https://127.0.0.1:19443"
	pub, e := NewNoticePublisher(origin, dir+"/pv/ca.crt", dir+"/pv/client.crt", dir+"/pv/client.key")
	if e != nil {
		t.Fatal(e)
	}
	s.Publisher = pub
	submitEvent(t, h, id, "friend_request", 202)
	if e = s.publishNotices(context.Background()); e != nil {
		t.Fatal(e)
	}
	run := exec.Command(os.Getenv("BLUSTONE_CHAT_E2E_PYTHON"), "-c", `
import sys,asyncio,aiohttp
from pathlib import Path
from unittest.mock import Mock,AsyncMock
from pv_commands import PVClient
from queue_notifications import BrokerNotificationWorker
async def main():
    pv=PVClient(*sys.argv[1:6],Path(sys.argv[6]))
    client=Mock()
    dm=Mock(send=AsyncMock())
    client.get_user.return_value.create_dm=AsyncMock(return_value=dm)
    worker=BrokerNotificationWorker(pv,Mock(),client)
    async with aiohttp.ClientSession() as session:
        worker.broker.session=session
        await worker.once()
    dm.send.assert_awaited_once()
    assert 'friend request' in dm.send.await_args.args[0]
asyncio.run(main())
`, bridge, server.URL, ca, cert, key, filepath.Join(temp, "ops.sqlite3"))
	run.Dir = os.Getenv("BLUSTONE_CHAT_E2E_PATH")
	run.Env = append(os.Environ(), "NATARA_QUEUE_ORIGIN="+origin, "NATARA_QUEUE_CA="+dir+"/chat/ca.crt", "NATARA_QUEUE_CERT="+dir+"/chat/client.crt", "NATARA_QUEUE_KEY="+dir+"/chat/client.key")
	if b, e := run.CombinedOutput(); e != nil {
		t.Fatal(string(b), e)
	}
}
