// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type NoticePublisher struct {
	client   *http.Client
	endpoint string
}

func NewNoticePublisher(origin, ca, cert, key string) (*NoticePublisher, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("invalid notification queue origin")
	}
	roots := x509.NewCertPool()
	pem, err := os.ReadFile(ca)
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid notification queue CA")
	}
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{pair}}}
	return &NoticePublisher{&http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, strings.TrimSuffix(origin, "/") + "/v1/notification/submit"}, nil
}

func brokerPayload(n Notice) map[string]string {
	p := map[string]string{"notice_id": n.ID, "type": "notification.dm.v1", "recipient_discord_id": n.Recipient, "kind": n.Kind}
	if n.Kind == supportKind {
		p["reference"] = n.Incident
	}
	if n.ServerID > 0 {
		p["server_id"] = strconv.Itoa(int(n.ServerID))
	}
	if n.Kind == "maintenance_reminder" && n.StartsAt != nil {
		p["maintenance_starts_at"] = n.StartsAt.UTC().Format(time.RFC3339)
	}
	if n.ResumeAt != nil {
		p["resume_at"] = n.ResumeAt.UTC().Format(time.RFC3339)
	}
	return p
}

// Anchor expiry and idempotency to the original PV event on every retry.
// No SQLite transaction stays open during network I/O.
func (p *NoticePublisher) submit(ctx context.Context, d Notice) error {
	payload := brokerPayload(Notice{ID: d.ID, Recipient: d.Recipient, Kind: d.Kind, ServerID: d.ServerID, StartsAt: d.StartsAt, ResumeAt: d.ResumeAt})
	ttl := (d.Expires.Sub(d.Created) + time.Second - 1) / time.Second
	data, err := json.Marshal(map[string]any{"payload": payload, "at": d.Created.UTC(), "ttl_seconds": ttl})
	if err != nil {
		return err
	}
	return p.post(ctx, d.ID, data)
}

func (p *NoticePublisher) post(ctx context.Context, key string, data []byte) error {
	req, err := http.NewRequestWithContext(ctx, "POST", p.endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("Content-Type", "application/json")
	res, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var receipt struct {
		ID string `json:"id"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&receipt) != nil || receipt.ID == "" {
		return errors.New("queue submission failed")
	}
	return nil
}

func (s *Service) publishNotices(ctx context.Context) error {
	for range 20 {
		rows, err := s.nextNotices(ctx, 1)
		if err != nil || len(rows) == 0 {
			return err
		}
		d := rows[0]
		if err = s.Publisher.submit(ctx, d); err != nil {
			// The next attempt uses the same idempotency key.
			return err
		}
		if err = s.markPublished(ctx, d.ID); err != nil {
			return err
		}
	}
	return nil
}
