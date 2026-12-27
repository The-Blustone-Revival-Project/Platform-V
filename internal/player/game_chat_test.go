// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/registry"
	"blustone-platformv/internal/storage"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestChatLoginBinding(t *testing.T) {
	s := fixture(t)
	v := link(t, s, "2001")
	family := [32]byte{5}
	digest := sha256.Sum256(family[:])
	ctx := storage.WithChatLanguage(accounts.WithFamily(accounts.WithServerSelection(context.Background(), 4), family), "ko")
	login := func() {
		if _, e := s.Accounts.Authenticate(ctx, "_SR", v.PVID, v.Token); e != nil {
			t.Fatal(e)
		}
	}
	login()
	if e := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		_, e := tx.Exec("UPDATE accounts SET nickname='River' WHERE pvid=?", v.PVID)
		return e
	}); e != nil {
		t.Fatal(e)
	}
	expiry := s.now().Add(time.Hour)
	g, e := s.chatGrant(ctx, 4, digest[:], expiry)
	if e != nil || g.Name != "River" || g.Language != "ko" || len(g.LoginID) != 64 || g.Until.Sub(s.now()) != 5*time.Minute {
		t.Fatal(g, e)
	}
	configureTestValidator(t, s, true)
	if e = s.Registry.Repo.System(ctx, func(st *registry.State) error {
		v := st.Servers[4]
		v.Health.Status = "healthy"
		st.Servers[4] = v
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sessions/identify" {
			t.Error("unexpected permission")
		}
		json.NewEncoder(w).Encode(map[string]any{"family_hash": digest[:], "expires_at": expiry})
	}))
	defer api.Close()
	call := func(role, body string, want int) chatGrant {
		r := trustedRequest("POST", "unused", body, "2001")
		r.URL.Path = "/internal/accounts/v1/resolve-chat-context"
		uri := r.TLS.PeerCertificates[0].URIs[0].String()
		handler := &GameChat{svc: s, client: api.Client(), sessions: api.URL, bindings: map[string]ChatBinding{uri: {Role: role, WorldOwners: map[int32]string{4: "2001"}}}}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("resolve %d, want %d", w.Code, want)
		}
		var result chatGrant
		if want == 200 && json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatal("invalid grant")
		}
		return result
	}
	body := `{"world":4,"token":"` + strings.Repeat("a", 43) + `"}`
	call("statistics", body, 403)
	grant := call("adapter", body, 200)
	if len(grant.SocketID) != 64 || grant.PVID != v.PVID {
		t.Fatal("invalid grant")
	}
	renewed := call("adapter", `{"world":4,"reference":"`+grant.Reference+`"}`, 200)
	if renewed.LoginID != grant.LoginID || renewed.SocketID != grant.SocketID {
		t.Fatal("identity changed")
	}
	if _, e = s.chatGrant(ctx, 5, digest[:], expiry); e == nil {
		t.Fatal("wrong world")
	}
	if _, e = s.chatGrant(ctx, 4, digest[:], s.now()); e == nil {
		t.Fatal("expired")
	}
	login()
	if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		var n int
		return tx.QueryRow("SELECT 1 FROM chat_revocations WHERE id=?", g.LoginID).Scan(&n)
	}); e != nil {
		t.Fatal(e)
	}
	c := chatCounters{PVID: v.PVID, World: 4, Social: 7, Days: 2, Best: 1}
	if e = s.saveChat(ctx, c); e != nil {
		t.Fatal(e)
	}
	stats, e := s.Statistics(ctx, v.PVID)
	if e != nil || len(stats.Records) != 1 || stats.Records[0].Chat.Social != 7 {
		t.Fatal("missing chat statistics", e)
	}
	c.Social = 1
	if e = s.saveChat(ctx, c); e != nil {
		t.Fatal(e)
	}
	if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		var n int
		return tx.QueryRow("SELECT 1 FROM chat_stats WHERE social=7").Scan(&n)
	}); e != nil {
		t.Fatal(e)
	}
}
func TestSeparateGameChatPart(t *testing.T) {
	s := fixture(t)
	s.Messages = &MessageSubscriptions{Services: map[string]MessageService{"gc": {Kind: "game-chat", Exports: true}}}
	c, e := s.planExport(s.now(), nil, false, registry.State{})
	if e != nil || len(c.Parts) != 2 || !c.Parts[1].GameChat || c.Parts[1].matches(MessageService{Kind: "chat"}) {
		t.Fatal(c, e)
	}
}
