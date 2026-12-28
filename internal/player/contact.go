// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"blustone-platformv/internal/registry"
)

const supportKind = "pv_support_received"
const supportDocument = "support-outbox-v1"

var contactKey = regexp.MustCompile("^[a-f0-9]{32}$")

// The pv_support assignment grants no registry, player, or mailbox privileges.
func (s *Service) ConfigurePVSupport(raw string) error {
	if raw == "" {
		s.PVSupportRecipients = nil
		return nil
	}
	if s.Privacy == nil || s.Publisher == nil {
		return errors.New("support requires account and notification queues")
	}
	ids := map[string]bool{}
	for _, value := range strings.Split(raw, ",") {
		id := strings.TrimSpace(value)
		if !registry.ValidDiscordID(id) || ids[id] || len(ids) >= 32 {
			return errors.New("invalid PV_SUPPORT_DISCORD_IDS")
		}
		ids[id] = true
	}
	s.PVSupportRecipients = ids
	return nil
}

type contactInput struct{ Email, Message string }

func (v *contactInput) valid() bool {
	v.Email = strings.TrimSpace(v.Email)
	v.Message = strings.TrimSpace(strings.ReplaceAll(v.Message, "\r\n", "\n"))
	_, domain, _ := strings.Cut(v.Email, "@")
	a, err := mail.ParseAddress(v.Email)
	if err != nil || a.Address != v.Email || len(v.Email) > 254 || !strings.Contains(domain, ".") || strings.ContainsAny(v.Email, " \t\r\n") {
		return false
	}
	return v.Message != "" && utf8.RuneCountInString(v.Message) <= 4000 && strings.IndexFunc(v.Message, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) < 0
}

type supportReceipt struct {
	Reference, Fingerprint, Sender string
	Received                       time.Time
	Pending                        *contactInput `json:",omitempty"`
}

// Short-lived replay receipts and unsubmitted mail stay encrypted in PV.
// Remove message content immediately after the broker acknowledges submission.
func (s *Service) supportTx(ctx context.Context, fn func(*sql.Tx, map[string]supportReceipt) error) error {
	return s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		raw, err := s.Store.ReadDocument(ctx, tx, supportDocument)
		if err != nil {
			return err
		}
		entries := map[string]supportReceipt{}
		if len(raw) > 0 {
			if err = json.Unmarshal(raw, &entries); err != nil {
				return err
			}
		}
		now := s.now()
		for k, r := range entries {
			if !now.Before(r.Received.AddDate(1, 0, 0)) || (r.Pending == nil && now.Sub(r.Received) >= 24*time.Hour) {
				delete(entries, k)
			}
		}
		if err = fn(tx, entries); err != nil {
			return err
		}
		if len(entries) == 0 && len(raw) == 0 {
			return nil
		}
		next, err := json.Marshal(entries)
		if err != nil || bytes.Equal(raw, next) {
			return err
		}
		return s.Store.WriteDocument(ctx, tx, supportDocument, next)
	})
}

func (p Public) contact(w http.ResponseWriter, r *http.Request) {
	fail := func(status int) { send(w, status, map[string]string{"error": "contact_unavailable"}) }
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		fail(405)
		return
	}
	s := p.Service
	origin, err := url.Parse(s.PublicURL)
	if err != nil || origin.Host != r.Host || r.Header.Get("Origin") != s.PublicURL {
		fail(403)
		return
	}
	if len(s.PVSupportRecipients) == 0 {
		fail(503)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		fail(415)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	var v contactInput
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	dec.DisallowUnknownFields()
	if !contactKey.MatchString(key) || dec.Decode(&v) != nil || dec.Decode(new(any)) != io.EOF || !v.valid() {
		fail(400)
		return
	}
	ctx := r.Context()
	now := s.now()
	ref := make([]byte, 8)
	if _, err = rand.Read(ref); err != nil {
		fail(503)
		return
	}
	item := supportReceipt{Reference: strings.ToUpper(hex.EncodeToString(ref)), Received: now, Sender: digest(strings.ToLower(v.Email)), Fingerprint: digest(v.Email + "\x00" + v.Message), Pending: &v}
	status := 202
	err = s.supportTx(ctx, func(tx *sql.Tx, entries map[string]supportReceipt) error {
		if old, ok := entries[key]; ok {
			if old.Fingerprint != item.Fingerprint {
				status = 409
			}
			item = old
			return nil
		}
		// Bound public intake without keeping addresses from the network or trusting proxy headers.
		recent, same, pending := 0, 0, 0
		for _, old := range entries {
			if old.Pending != nil {
				pending++
			}
			if now.Sub(old.Received) < time.Hour {
				recent++
				if old.Sender == item.Sender {
					same++
				}
			}
		}
		if same >= 3 || recent >= 60 || pending >= 128 {
			status = 429
			return nil
		}
		entries[key] = item
		return s.noticeTx(ctx, tx, func(st *noticeState) error {
			for actor := range s.PVSupportRecipients {
				if e := s.enqueue(ctx, tx, st, Notice{Recipient: actor, Kind: supportKind, Incident: item.Reference, Expires: now.Add(24 * time.Hour)}); e != nil {
					return e
				}
			}
			return nil
		})
	})
	if err != nil {
		fail(503)
		return
	}
	if status != 202 {
		fail(status)
		return
	}
	send(w, 202, map[string]string{"reference": item.Reference, "status": "queued"})
}

// Submit one item per tick outside the SQLite transaction. The fixed deadline
// and key prevent retries from extending retention or duplicating a delivery.
func (s *Service) relaySupport(ctx context.Context) error {
	var key string
	var r supportReceipt
	err := s.supportTx(ctx, func(_ *sql.Tx, entries map[string]supportReceipt) error {
		for k, item := range entries {
			if item.Pending != nil {
				key, r = k, item
				break
			}
		}
		return nil
	})
	if err != nil || key == "" || s.Privacy == nil {
		return err
	}
	payload := map[string]string{"type": "pv.support.email.v1", "reference": r.Reference, "reply_to": r.Pending.Email, "message": r.Pending.Message, "received_at": r.Received.Format(time.RFC3339Nano)}
	_, err = s.Privacy.producer.call(ctx, "pv-support-email/submit", r.Reference, map[string]any{"payload": payload, "expires_at": r.Received.AddDate(1, 0, 0), "max_attempts": 30})
	if err != nil {
		return err
	}
	return s.supportTx(ctx, func(_ *sql.Tx, entries map[string]supportReceipt) error {
		if current, ok := entries[key]; ok && current.Reference == r.Reference {
			current.Pending = nil
			entries[key] = current
		}
		return nil
	})
}
