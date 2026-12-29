// SPDX-License-Identifier: GPL-3.0-only
package mailbox

import (
	"blustone-platformv/internal/registry"
	"blustone-platformv/pkg/mailgrant"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

type Grant = mailgrant.Grant
type Destination interface {
	OwnerID() string
	Apply(context.Context, Grant) error
}

func receipt(l letter) object {
	// Zero means leave the native wallet unchanged. Mail cannot mint Manda.
	return object{"message_id": l.ID, "iap_quantity": 0, "free_iap_quantity": 0, "content_result": object{"item_list": l.Body.Attachment.Items}}
}

func prepareGrant(ctx context.Context, tx *sql.Tx, l letter) error {
	if l.World <= 0 || l.Body.Attachment == nil || l.Archived || l.HiddenReceived || (l.State != "available" && l.State != "pending") {
		return Invalid
	}
	_, err := tx.ExecContext(ctx, "UPDATE mail_delivery SET state='pending' WHERE id=?", l.ID)
	return err
}

// RecoverOpened handles letters opened by older versions before Read could
// collect rewards. Never claim unseen mail or retry a new unread claim here.
// Bound startup work and let the recipient retry via Read if a world is down.
func (s *Service) RecoverOpened(ctx context.Context, limit int) (int, error) {
	return s.recoverGrants(ctx, limit, false)
}
func (s *Service) recoverGrants(ctx context.Context, limit int, expiredOnly bool) (int, error) {
	var after int64
	now := time.Now().Unix()
	cutoff := now - s.retentionSeconds()
	var completed int
	var failure error
	for range limit {
		var l letter
		err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
			var err error
			// A pending grant was already requested. Once the letter expires,
			// only the worker can resolve a lost receipt using its original grant ID.
			l, err = scan(s.Store, tx.QueryRowContext(ctx, selectMail+`d.world>0 AND d.state IN ('available','pending') AND d.archived=0 AND d.hide_recipient=0 AND b.frozen=0
 AND ((d.state='pending' AND (m.sent_at<=? OR (d.expires>0 AND d.expires<=?)))
 OR (?=0 AND d.opened=1 AND d.state IN ('available','pending') AND m.sent_at>? AND (d.expires=0 OR d.expires>?)))
 AND d.id>? ORDER BY d.id LIMIT 1`, cutoff, now, expiredOnly, cutoff, now, after))
			if err != nil {
				return err
			}
			return prepareGrant(ctx, tx, l)
		})
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return completed, err
		}
		after = l.ID
		if _, err = s.redeem(ctx, l); err != nil {
			failure = err
			continue
		}
		completed++
	}
	return completed, failure
}

// A grant has one random key for the lifetime of its letter. Never hold the
// accounts database while waiting for the world. Concurrent and lost replies
// rely on the world's transactional deduplication, not an in-memory lock.
func (s *Service) redeem(ctx context.Context, l letter) (object, error) {
	dst := s.Worlds[l.World]
	if dst == nil || dst.OwnerID() != l.Body.Owner || s.Authorize == nil || s.Authorize(ctx, l.World, l.Body.Owner) != nil {
		return nil, Unavailable
	}
	if err := dst.Apply(ctx, Grant{ID: l.Grant, World: l.World, PVID: l.To, Items: l.Body.Attachment.Items}); err != nil {
		return nil, Unavailable
	}
	result := receipt(l)
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		r, e := tx.ExecContext(ctx, "UPDATE mail_delivery SET state='taken',opened=1 WHERE id=? AND grant_id=? AND state IN ('pending','taken')", l.ID, l.Grant)
		if e != nil {
			return e
		}
		n, e := r.RowsAffected()
		if e != nil || n != 1 {
			return Unavailable
		}
		m := session{Service: s, ctx: ctx, tx: tx, id: l.To, world: l.World, now: time.Now().Unix()}
		result["unread_count"], e = m.unread()
		return e
	})
	return result, err
}

type endpoint struct {
	owner, address, summary string
	client                  *http.Client
}

func (e endpoint) OwnerID() string { return e.owner }

func (e endpoint) Apply(ctx context.Context, g Grant) error {
	raw, err := json.Marshal(g)
	if err != nil {
		return err
	}
	r, err := http.NewRequestWithContext(ctx, "POST", e.address, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return Unavailable
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
	var receipt struct {
		ID      string `json:"grant_id"`
		Applied bool   `json:"applied"`
	}
	if err != nil || len(b) > 4096 || !registry.ValidJSON(b) || json.Unmarshal(b, &receipt) != nil || !receipt.Applied || receipt.ID != g.ID {
		return Unavailable
	}
	return nil
}

// Grant destinations are operator-controlled. Never dial a URL from a
// registered world, a message body or the public game client.
func Load(path string) (map[int32]Destination, error) {
	out := map[int32]Destination{}
	if path == "" {
		return out, nil
	}
	b, err := os.ReadFile(path)
	if err != nil || !registry.ValidJSON(b) {
		return nil, Invalid
	}
	var cfg struct {
		Worlds []struct {
			World   int32  `json:"world_id"`
			Owner   string `json:"owner_discord_id"`
			URL     string `json:"url"`
			Summary string `json:"summary_url"`
			CA      string `json:"ca_file"`
			Cert    string `json:"cert_file"`
			Key     string `json:"key_file"`
		} `json:"worlds"`
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&cfg) != nil || cfg.Worlds == nil {
		return nil, Invalid
	}
	for _, c := range cfg.Worlds {
		u, err := url.Parse(c.URL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || c.World <= 0 || !registry.ValidDiscordID(c.Owner) || out[c.World] != nil {
			return nil, Invalid
		}
		if c.Summary != "" {
			v, e := url.Parse(c.Summary)
			if e != nil || v.Scheme != "https" || v.Host != u.Host || v.User != nil || v.RawQuery != "" || v.Fragment != "" || v.Path == u.Path {
				return nil, Invalid
			}
		}
		cert, err := tls.LoadX509KeyPair(c.Cert, c.Key)
		if err != nil {
			return nil, Invalid
		}
		ca, err := os.ReadFile(c.CA)
		roots := x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(ca) {
			return nil, Invalid
		}
		tc := &tls.Config{MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.SecP384r1MLKEM1024}, RootCAs: roots, Certificates: []tls.Certificate{cert}}
		out[c.World] = endpoint{c.Owner, c.URL, c.Summary, &http.Client{Transport: &http.Transport{TLSClientConfig: tc}, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	}
	return out, nil
}

// Summary reads the selected world's save without creating one. A configured
// destination must explicitly return the starting or saved balance for new and returning users.
type Summary struct {
	Free   uint32
	Area10 bool
	Exists bool
}

func (s *Service) HasSummary(world int32) bool {
	e, ok := s.Worlds[world].(endpoint)
	return ok && e.summary != ""
}
func (s *Service) Summary(ctx context.Context, world int32, id uint32) (Summary, error) {
	e, ok := s.Worlds[world].(endpoint)
	if !ok || e.summary == "" || s.Authorize == nil || s.Authorize(ctx, world, e.owner) != nil {
		return Summary{}, Unavailable
	}
	raw, _ := json.Marshal(map[string]any{"world_id": world, "pvid": id})
	req, err := http.NewRequestWithContext(ctx, "POST", e.summary, bytes.NewReader(raw))
	if err != nil {
		return Summary{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := e.client.Do(req)
	if err != nil {
		return Summary{}, Unavailable
	}
	defer res.Body.Close()
	var body struct {
		World  int32   `json:"world_id"`
		ID     uint32  `json:"pvid"`
		Exists *bool   `json:"exists"`
		Free   *uint32 `json:"free_manda"`
		Area10 bool    `json:"area10"`
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 2049))
	if err != nil || res.StatusCode != 200 || len(data) > 2048 || !registry.ValidJSON(data) || json.Unmarshal(data, &body) != nil || body.World != world || body.ID != id || body.Exists == nil || body.Free == nil || (!*body.Exists && (*body.Free != 0 || body.Area10)) {
		return Summary{}, Unavailable
	}
	return Summary{Free: *body.Free, Area10: body.Area10, Exists: *body.Exists}, nil
}

// Visitors uses the same owner-checked mTLS destination as the single-save
// summary. No player names, timestamps or relationship data leave PV.
func (s *Service) Visitors(ctx context.Context, world int32, ids []uint32) ([]uint32, error) {
	e, ok := s.Worlds[world].(endpoint)
	if !ok || e.summary == "" || len(ids) == 0 || len(ids) > 100 || s.Authorize == nil || s.Authorize(ctx, world, e.owner) != nil {
		return nil, Unavailable
	}
	raw, _ := json.Marshal(map[string]any{"world_id": world, "candidate_ids": ids})
	req, err := http.NewRequestWithContext(ctx, "POST", e.summary, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := e.client.Do(req)
	if err != nil {
		return nil, Unavailable
	}
	defer res.Body.Close()
	var body struct {
		World int32    `json:"world_id"`
		IDs   []uint32 `json:"eligible_ids"`
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 2049))
	if err != nil || res.StatusCode != 200 || len(data) > 2048 || !registry.ValidJSON(data) || json.Unmarshal(data, &body) != nil || body.World != world || body.IDs == nil || len(body.IDs) > len(ids) {
		return nil, Unavailable
	}
	return body.IDs, nil
}

// SupplyPreview checks the world's live worker configuration and (optionally)
// save existence. Reuse the configured mTLS summary channel, never public URLs.
func (s *Service) SupplyPreview(ctx context.Context, world int32, owner string, id uint32) (bool, int64, map[string]string, error) {
	e, ok := s.Worlds[world].(interface {
		Destination
		CheckSupply(context.Context, int32, uint32) (bool, int64, map[string]string, error)
	})
	if !ok || e.OwnerID() != owner || s.Authorize == nil || s.Authorize(ctx, world, owner) != nil {
		return false, 0, nil, Unavailable
	}
	return e.CheckSupply(ctx, world, id)
}
func (e endpoint) CheckSupply(ctx context.Context, world int32, id uint32) (bool, int64, map[string]string, error) {
	if e.summary == "" {
		return false, 0, nil, Unavailable
	}
	data, _ := json.Marshal(map[string]any{"world_id": world, "pvid": id, "supply_preview": true})
	req, err := http.NewRequestWithContext(ctx, "POST", e.summary, bytes.NewReader(data))
	if err != nil {
		return false, 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := e.client.Do(req)
	if err != nil {
		return false, 0, nil, Unavailable
	}
	defer res.Body.Close()
	var v struct {
		World    int32             `json:"world_id"`
		Enabled  bool              `json:"enabled"`
		Lifetime int64             `json:"claim_seconds"`
		Items    map[string]string `json:"items"`
		Exists   bool              `json:"exists"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 128<<10)).Decode(&v) != nil || v.World != world || !v.Enabled || v.Lifetime < 60 || v.Lifetime > 365*86400 {
		return false, 0, nil, Unavailable
	}
	return v.Exists, v.Lifetime, v.Items, nil
}
