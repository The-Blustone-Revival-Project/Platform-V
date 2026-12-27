// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// Only trusted Transport adapters resolve identities. Separate backend
// identities may submit cumulative counters but cannot resolve tokens.
type ChatBinding struct {
	Role        string
	WorldOwners map[int32]string
}
type GameChat struct {
	svc               *Service
	client            *http.Client
	sessions, backend string
	bindings          map[string]ChatBinding
}

func (s *Service) ConfigureChat(get func(string) string) (*GameChat, error) {
	cfg := get("GAME_CHAT_BINDINGS")
	if cfg == "" {
		return nil, nil
	}
	g := &GameChat{svc: s, sessions: strings.TrimSuffix(get("GAME_CHAT_SESSIONS"), "/"), backend: strings.TrimSuffix(get("GAME_CHAT_ORIGIN"), "/")}
	if json.Unmarshal([]byte(cfg), &g.bindings) != nil || len(g.bindings) == 0 {
		return nil, errors.New("invalid chat bindings")
	}
	for k, b := range g.bindings {
		if !strings.HasPrefix(k, "spiffe://") || len(b.WorldOwners) == 0 || (b.Role != "adapter" && b.Role != "statistics") {
			return nil, errors.New("invalid chat identity")
		}
		for w, o := range b.WorldOwners {
			if w <= 0 || o == "" {
				return nil, errors.New("invalid chat world")
			}
		}
	}
	for _, origin := range []string{g.backend, g.sessions} {
		pub, err := NewNoticePublisher(origin, get("GAME_CHAT_CA"), get("GAME_CHAT_CERT"), get("GAME_CHAT_KEY"))
		if err != nil {
			return nil, err
		}
		g.client = pub.client
	}
	s.Chat = g
	return g, nil
}
func (g *GameChat) read(ctx context.Context, address string, body, dst any) error {
	raw, _ := json.Marshal(body)
	r, e := http.NewRequestWithContext(ctx, "POST", address, bytes.NewReader(raw))
	if e != nil {
		return e
	}
	r.Header.Set("Content-Type", "application/json")
	res, e := g.client.Do(r)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("service unavailable")
	}
	return json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(dst)
}
func (s *Service) gameChatSnapshot(ctx context.Context, world int32) presenceSnapshot {
	if s.Chat == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	var snapshot presenceSnapshot
	if s.Chat.read(ctx, s.Chat.backend+"/presence", map[string]int32{"world": world}, &snapshot) != nil {
		return nil
	}
	return snapshot
}

type chatGrant struct {
	World                                        int32
	PVID                                         uint32
	Name, Language, Reference, LoginID, SocketID string
	Generation                                   int64
	Until                                        time.Time
	Blocks                                       []uint32
}
type chatCounters struct {
	World                               int32
	PVID                                uint32
	LastSeen, Social, Guild, Days, Best int64
}

func (g *GameChat) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 || len(r.TLS.PeerCertificates[0].URIs) != 1 {
		w.WriteHeader(403)
		return
	}
	b := g.bindings[r.TLS.PeerCertificates[0].URIs[0].String()]
	ctx := r.Context()
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if e != nil || !registry.ValidJSON(raw) {
		w.WriteHeader(400)
		return
	}
	var target struct{ World int32 }
	if json.Unmarshal(raw, &target) != nil || b.WorldOwners[target.World] == "" || g.svc.Registry.AuthorizeValidator(ctx, target.World, b.WorldOwners[target.World]) != nil {
		w.WriteHeader(403)
		return
	}
	if r.URL.Path == "/internal/accounts/v1/chat-statistics" && b.Role == "statistics" {
		var c chatCounters
		if decode(raw, &c) != nil || c.PVID == 0 || min(c.Social, c.Guild, c.Days, c.Best) < 0 || c.Best > c.Days || c.Social > 1<<50 || c.Guild > 1<<50 || c.Days > c.Social+c.Guild {
			w.WriteHeader(400)
			return
		}
		if err := g.svc.saveChat(ctx, c); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				w.WriteHeader(410)
			} else {
				w.WriteHeader(503)
			}
			return
		}
		w.WriteHeader(204)
		return
	}
	if b.Role != "adapter" || r.URL.Path != "/internal/accounts/v1/resolve-chat-context" {
		w.WriteHeader(403)
		return
	}
	var req struct {
		World            int32
		Token, Reference string
	}
	if decode(raw, &req) != nil || !((len(req.Token) == 43 && req.Reference == "") || (len(req.Reference) == 64 && req.Token == "")) {
		w.WriteHeader(400)
		return
	}
	st, e := g.svc.Servers(ctx)
	if e != nil || st.Servers[target.World].ClientState(g.svc.now()) == 5 {
		w.WriteHeader(403)
		return
	}
	var ident struct {
		Family []byte    `json:"family_hash"`
		Expiry time.Time `json:"expires_at"`
	}
	if g.read(ctx, g.sessions+"/v1/sessions/identify", map[string]string{"token": req.Token + req.Reference}, &ident) != nil || len(ident.Family) != 32 {
		w.WriteHeader(403)
		return
	}
	grant, e := g.svc.chatGrant(ctx, target.World, ident.Family, ident.Expiry)
	if e != nil {
		w.WriteHeader(403)
		return
	}
	grant.Reference = req.Reference
	if req.Token != "" {
		d := sha256.Sum256([]byte(req.Token))
		grant.Reference = hex.EncodeToString(d[:])
	}
	socket := sha256.Sum256([]byte(grant.Reference))
	grant.SocketID = hex.EncodeToString(socket[:])
	send(w, 200, grant)
}
func (s *Service) chatGrant(ctx context.Context, world int32, family []byte, expiry time.Time) (chatGrant, error) {
	now := s.now()
	grant := chatGrant{World: world, Until: now.Add(5 * time.Minute)}
	if expiry.Before(grant.Until) {
		grant.Until = expiry
	}
	e := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		var end int64
		err := tx.QueryRowContext(ctx, `SELECT g.pvid,a.nickname,g.login_generation,g.otp_expires_at,l.language,l.grant_id
 FROM game_sessions g JOIN accounts a USING(pvid) LEFT JOIN chat_language l USING(pvid,app_code)
 WHERE g.family_hash=? AND g.world_id=? AND g.app_code=? AND a.account_kind='player'
 AND (a.frozen=0 OR a.resume_at<=?) AND g.otp_expires_at>?`, family, world, s.gameApp(world), now.Unix(), now.Unix()).Scan(&grant.PVID, &grant.Name, &grant.Generation, &end, &grant.Language, &grant.LoginID)
		if err != nil {
			return err
		}
		if end < grant.Until.Unix() {
			grant.Until = time.Unix(end, 0)
		}
		if !grant.Until.After(now) || grant.Name == "" {
			return sql.ErrNoRows
		}
		rows, err := tx.QueryContext(ctx, `SELECT target_pvid FROM social_edges WHERE kind='block' AND source_pvid=? UNION SELECT source_pvid FROM social_edges WHERE kind='block' AND target_pvid=?`, grant.PVID, grant.PVID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id uint32
			if err = rows.Scan(&id); err != nil {
				return err
			}
			grant.Blocks = append(grant.Blocks, id)
		}
		return rows.Err()
	})
	return grant, e
}
func (s *Service) saveChat(ctx context.Context, c chatCounters) error {
	return s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		var exists int
		if e := tx.QueryRowContext(ctx, "SELECT 1 FROM account_visits WHERE pvid=? AND server_id=?", c.PVID, c.World).Scan(&exists); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, `INSERT INTO chat_stats VALUES(?,?,?,?,?,?)
 ON CONFLICT(pvid,server_id) DO UPDATE SET social=excluded.social,guild=excluded.guild,days=excluded.days,best=excluded.best
 WHERE excluded.social>=social AND excluded.guild>=guild AND excluded.days>=days AND excluded.best>=best`, c.PVID, c.World, c.Social, c.Guild, c.Days, c.Best)
		return e
	})
}

// The session trigger writes a random grant ID in the same commit as logout.
// No PVID, access token or family hash goes to the broker.
func (s *Service) revokeChat(ctx context.Context) error {
	type invalidation struct {
		id string
		at int64
	}
	var batch []invalidation
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		if _, e := tx.ExecContext(ctx, "DELETE FROM chat_revocations WHERE at<=unixepoch()-600"); e != nil {
			return e
		}
		if s.Chat == nil {
			return nil
		}
		rows, e := tx.QueryContext(ctx, "SELECT id,at FROM chat_revocations ORDER BY at LIMIT 64")
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var v invalidation
			if e = rows.Scan(&v.id, &v.at); e != nil {
				return e
			}
			batch = append(batch, v)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	for _, v := range batch {
		_, e := s.Privacy.producer.call(ctx, "game-chat-revoke/submit", v.id, map[string]any{"at": time.Unix(v.at, 0).UTC(), "ttl_seconds": 600, "payload": map[string]string{"type": "chat.revoke.v1", "id": v.id}})
		if e != nil {
			return e
		}
		if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
			_, e := tx.ExecContext(ctx, "DELETE FROM chat_revocations WHERE id=?", v.id)
			return e
		}); e != nil {
			return e
		}
	}
	return nil
}
