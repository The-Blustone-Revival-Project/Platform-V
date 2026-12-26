// SPDX-License-Identifier: GPL-3.0-only
// Package mailbox hosts platform notices and world-specific correspondence.
// Only the server that issued an attachment can commit it to inventory.
package mailbox

import (
	"blustone-platformv/internal/storage"
	"blustone-platformv/pkg/mailgrant"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

var Invalid = errors.New("invalid mail request")
var Unavailable = errors.New("mail delivery unavailable")
var token = regexp.MustCompile("^[a-zA-Z0-9_.:-]{1,100}$")

type Service struct {
	Store     *storage.SQLite
	App       string
	Worlds    map[int32]Destination
	Authorize func(context.Context, int32, string) error
}

type Item = mailgrant.Item
type Attachment struct {
	Description string `json:"description"`
	Items       []Item `json:"item_list"`
}

type Publish struct {
	PVID       uint32      `json:"pvid"`
	Event      string      `json:"event_id"`
	Content    string      `json:"content"`
	Expires    int64       `json:"expires_at,omitempty"`
	Attachment *Attachment `json:"attachment,omitempty"`
}

type body struct {
	Text       string
	Attachment *Attachment
	Owner      string
}

type letter struct {
	ID                                         int64
	From, To                                   uint32
	World                                      int32
	Created, Expires                           int64
	Grant, State                               string
	Read, Archived, HiddenSent, HiddenReceived bool
	Sender, Receiver                           string
	Body                                       body
}

func (l letter) aad() string {
	return fmt.Sprintf("%d:%d:%d:%d:%s", l.ID, l.From, l.To, l.World, l.Grant)
}

func validText(s string, n int) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0) && strings.TrimSpace(s) != "" && len(utf16.Encode([]rune(s))) <= n
}

func (s *Service) insert(ctx context.Context, tx *sql.Tx, l letter, event any) (int64, error) {
	var sender, grant any
	if l.From != 0 {
		sender = l.From
	}
	l.State = "none"
	if l.Body.Attachment != nil {
		var b [24]byte
		if _, err := rand.Read(b[:]); err != nil {
			return 0, err
		}
		l.Grant = hex.EncodeToString(b[:])
		grant = l.Grant
		l.State = "available"
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO player_mail(sender_pvid,recipient_pvid,sent_at,body_cipher) VALUES(?,?,?,X'')", sender, l.To, l.Created)
	if err != nil {
		return 0, err
	}
	l.ID, err = res.LastInsertId()
	if err != nil {
		return 0, err
	}
	raw, err := json.Marshal(l.Body)
	if err != nil {
		return 0, err
	}
	enc, err := s.Store.SealMail(raw, l.aad())
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE player_mail SET body_cipher=? WHERE id=?", enc, l.ID); err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO mail_delivery(id,world,expires,event,grant_id,state) VALUES(?,?,?,?,?,?)", l.ID, l.World, l.Expires, event, grant, l.State)
	return l.ID, err
}

const selectMail = `SELECT m.id,coalesce(m.sender_pvid,0),m.recipient_pvid,m.sent_at,d.world,d.expires,
 coalesce(d.grant_id,''),d.state,d.opened,d.archived,d.hide_sender,d.hide_recipient,
 coalesce(a.nickname,'System'),b.nickname,m.body_cipher FROM player_mail m JOIN mail_delivery d ON m.id=d.id
 LEFT JOIN accounts a ON a.pvid=m.sender_pvid JOIN accounts b ON b.pvid=m.recipient_pvid WHERE `

func scan(store *storage.SQLite, row interface{ Scan(...any) error }) (letter, error) {
	var l letter
	var enc []byte
	err := row.Scan(&l.ID, &l.From, &l.To, &l.Created, &l.World, &l.Expires, &l.Grant, &l.State, &l.Read, &l.Archived, &l.HiddenSent, &l.HiddenReceived, &l.Sender, &l.Receiver, &enc)
	if err != nil {
		return l, err
	}
	raw, err := store.OpenMail(enc, l.aad())
	if err != nil {
		return l, err
	}
	return l, json.Unmarshal(raw, &l.Body)
}

// Publish one addressed letter. The caller supplies the scope from the mTLS
// binding, never the request body. Event IDs are private to one recipient.
func (s *Service) Publish(ctx context.Context, world int32, owner string, p Publish) error {
	now := time.Now().Unix()
	if world < 0 || p.PVID == 0 || !token.MatchString(p.Event) || !validText(p.Content, 2000) || p.Expires < 0 {
		return Invalid
	}
	if a := p.Attachment; a != nil {
		if world == 0 || !validText(a.Description, 200) || len(a.Items) == 0 || len(a.Items) > 32 {
			return Invalid
		}
		for _, item := range a.Items {
			if !token.MatchString(item.Code) || item.Quantity == 0 {
				return Invalid
			}
		}
		if dest := s.Worlds[world]; dest == nil || dest.OwnerID() != owner {
			return Unavailable
		}
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d:%s:%d:%s", world, owner, p.PVID, p.Event))))
	return s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		var eligible bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM accounts WHERE pvid=? AND (?<>0 OR EXISTS(SELECT 1 FROM account_games WHERE pvid=? AND app_code=?)) AND
 (?=0 OR EXISTS(SELECT 1 FROM account_visits WHERE pvid=? AND server_id=?)))`, p.PVID, world, p.PVID, s.App, world, p.PVID, world).Scan(&eligible); err != nil {
			return err
		}
		if !eligible {
			return nil
		} // Avoid exposing player membership to operators.
		old, err := scan(s.Store, tx.QueryRowContext(ctx, selectMail+"d.event=?", key))
		msg := body{p.Content, p.Attachment, owner}
		if err == nil {
			a, _ := json.Marshal(old.Body)
			b, _ := json.Marshal(msg)
			if old.Expires != p.Expires || string(a) != string(b) {
				return Invalid
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if p.Expires != 0 && p.Expires <= now {
			return Invalid
		}
		_, err = s.insert(ctx, tx, letter{World: world, To: p.PVID, Created: now, Expires: p.Expires, Body: msg}, key)
		return err
	})
}
