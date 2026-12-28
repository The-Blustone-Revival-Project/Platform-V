// SPDX-License-Identifier: GPL-3.0-only
package mailbox

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/storage"
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type object = map[string]any

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (l letter) view(app string) object {
	var attachment any
	if a := l.Body.Attachment; a != nil {
		attachment = object{"description": a.Description, "item_list": a.Items, "iap_quantity": 0, "free_iap_quantity": 0}
	}
	return object{
		"id": l.ID, "app_code": app, "content": l.Body.Text, "created_datetime": l.Created,
		"sender_pvid": l.From, "sender_nickname": l.Sender,
		"receiver_pvid": l.To, "receiver_nickname": l.Receiver,
		"from_admin": flag(l.From == 0), "is_read": flag(l.Read),
		"is_archived": flag(l.Archived), "is_attachment_taken": flag(l.State == "none" || l.State == "taken"),
		"attachment": attachment,
	}
}

func (s *Service) Export(ctx context.Context, tx *sql.Tx, store *storage.SQLite, id uint32, app string) ([]object, error) {
	now := time.Now().Unix()
	rows, err := tx.QueryContext(ctx, selectMail+"(m.recipient_pvid=? OR m.sender_pvid=?)"+liveMail+" ORDER BY m.id", id, id, now-s.retentionSeconds(), now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []object{}
	for rows.Next() {
		l, err := scan(store, rows)
		if err != nil {
			return nil, err
		}
		v := l.view(app)
		v["world_id"] = l.World
		deadline := l.Created + s.retentionSeconds()
		if l.Expires != 0 {
			deadline = min(deadline, l.Expires)
		}
		v["expires_at"] = deadline
		v["delivery_state"] = l.State
		out = append(out, v)
	}
	return out, rows.Err()
}

const liveMail = " AND m.sent_at>? AND (d.expires=0 OR d.expires>?)"
const visible = " AND d.world IN (0,?)" + liveMail

func side(sent bool) string {
	if sent {
		return "m.sender_pvid=? AND d.hide_sender=0"
	}
	return "m.recipient_pvid=? AND d.hide_recipient=0"
}

type session struct {
	*Service
	ctx   context.Context
	tx    *sql.Tx
	id    uint32
	world int32
	now   int64
}

func (m session) unread() (int, error) {
	var n int
	err := m.tx.QueryRowContext(m.ctx, "SELECT count(*) FROM player_mail m JOIN mail_delivery d ON d.id=m.id WHERE "+side(false)+visible+" AND d.opened=0 AND d.archived=0", m.id, m.world, m.now-m.retentionSeconds(), m.now).Scan(&n)
	return n, err
}

func (m session) get(id int64, sent bool) (letter, error) {
	l, err := scan(m.Store, m.tx.QueryRowContext(m.ctx, selectMail+side(sent)+visible+" AND m.id=?", m.id, m.world, m.now-m.retentionSeconds(), m.now, id))
	if errors.Is(err, sql.ErrNoRows) {
		return l, Invalid
	}
	return l, err
}

func (m session) list(f url.Values, sent bool) (object, error) {
	page := map[string]int64{"length": 20}
	for _, k := range []string{"start", "length", "after", "before"} {
		if f.Has(k) {
			n, err := strconv.ParseUint(f.Get(k), 10, 63)
			if err != nil {
				return nil, Invalid
			}
			page[k] = int64(n)
		}
	}
	if page["length"] < 1 || page["length"] > 100 {
		return nil, Invalid
	}
	rows, err := m.tx.QueryContext(m.ctx, selectMail+side(sent)+visible+` AND (? OR d.archived=0)
 AND m.id>? AND (?=0 OR m.id<?) ORDER BY m.id DESC LIMIT ? OFFSET ?`, m.id, m.world, m.now-m.retentionSeconds(), m.now, sent, page["after"], page["before"], page["before"], page["length"], page["start"])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []object{}
	for rows.Next() {
		l, err := scan(m.Store, rows)
		if err != nil {
			return nil, err
		}
		v := l.view(m.App)
		// The client switches to the receiver's identity only when sender_pvid is zero.
		if sent {
			v["sender_pvid"] = 0
			v["sender_nickname"] = ""
		}
		list = append(list, v)
	}
	return object{"list": list}, rows.Err()
}

func (m session) send(f url.Values) (object, error) {
	to, err := strconv.ParseUint(f.Get("receiver_pvid"), 10, 32)
	text := f.Get("content")
	if err != nil || to == 0 || uint32(to) == m.id || f.Get("sender_pvid") != strconv.FormatUint(uint64(m.id), 10) || !validText(text, 400) || f.Get("item_code") != "" || (f.Has("item_quantity") && f.Get("item_quantity") != "0") {
		return nil, Invalid
	}
	// Require global friendship, no block in either direction and a visit
	// to this world. A visit establishes eligibility, not a game save.
	a, b := min(m.id, uint32(to)), max(m.id, uint32(to))
	var allowed bool
	err = m.tx.QueryRowContext(m.ctx, `SELECT EXISTS(SELECT 1 FROM friendships WHERE low_pvid=? AND high_pvid=?)
 AND EXISTS(SELECT 1 FROM account_visits WHERE pvid=? AND server_id=?)
 AND NOT EXISTS(SELECT 1 FROM social_edges WHERE kind='block' AND
 ((source_pvid=? AND target_pvid=?) OR (source_pvid=? AND target_pvid=?)))`, a, b, to, m.world, a, b, b, a).Scan(&allowed)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, Invalid
	}
	id, err := m.insert(m.ctx, m.tx, letter{World: m.world, From: m.id, To: uint32(to), Created: m.now, Body: body{Text: text}}, nil)
	return object{"id": id, "content_result": nil}, err
}

func (m session) mutate(op string, f url.Values) (object, error) {
	sent := op == "RemoveSent"
	remove := sent || op == "RemoveReceived"
	raw := f.Get("target_list")
	// Two different native clear operations have identical wire requests.
	// Never guess which box to erase.
	if remove {
		raw = strings.TrimSuffix(raw, ",")
	}
	parts := strings.Split(raw, ",")
	if len(parts) > 100 || (!remove && len(parts) != 1) {
		return nil, Invalid
	}
	ids := []int64{}
	seen := map[int64]bool{}
	for _, p := range parts {
		id, err := strconv.ParseUint(p, 10, 63)
		if err != nil || id == 0 || seen[int64(id)] {
			return nil, Invalid
		}
		seen[int64(id)] = true
		l, err := m.get(int64(id), sent)
		if err != nil {
			return nil, err
		}
		if l.State == "available" || l.State == "pending" {
			return nil, Invalid
		}
		update := map[string]string{"Archive": "archived=1,opened=1", "RemoveSent": "hide_sender=1", "RemoveReceived": "hide_recipient=1"}[op]
		if update == "" {
			return nil, Invalid
		}
		if _, err = m.tx.ExecContext(m.ctx, "UPDATE mail_delivery SET "+update+" WHERE id=?", id); err != nil {
			return nil, err
		}
		ids = append(ids, l.ID)
	}
	return object{"target_list": ids}, nil
}

// Native resolves the world inside the same serialized transaction as each
// mailbox operation. Client fields cannot override the OTP's world.
func (s *Service) Native(ctx context.Context, id uint32, otp, op string, f url.Values) (object, error) {
	var result object
	var claim letter
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		now := time.Now()
		if _, err := s.Store.VerifyOTPTx(ctx, tx, s.App, id, otp, now); err != nil {
			return err
		}
		m := session{Service: s, ctx: ctx, tx: tx, id: id, now: now.Unix()}
		if err := tx.QueryRowContext(ctx, "SELECT world_id FROM game_sessions WHERE pvid=? AND app_code=?", id, s.App).Scan(&m.world); err != nil {
			return err
		}
		if m.world <= 0 {
			return accounts.ErrCredentials
		}
		var err error
		switch op {
		case "GetReceivedList", "GetSentList":
			result, err = m.list(f, op == "GetSentList")
		case "GetUnreadCount":
			result = object{}
		case "Send":
			result, err = m.send(f)
			return err
		case "Archive", "RemoveReceived", "RemoveSent":
			result, err = m.mutate(op, f)
		case "Read", "TakeAttachment":
			field := "message_id"
			if op == "Read" {
				field = "target_list"
			}
			n, e := strconv.ParseUint(f.Get(field), 10, 63)
			if e != nil || n == 0 {
				return Invalid
			}
			claim, e = m.get(int64(n), false)
			if e != nil {
				return e
			}
			// The stock reader sends Read but exposes no claim button.
			// Keep new rewards unread until the world confirms delivery.
			if op == "Read" && (claim.State == "none" || claim.State == "taken") {
				_, err = tx.ExecContext(ctx, "UPDATE mail_delivery SET opened=1 WHERE id=?", claim.ID)
				result = object{"target_list": []int64{claim.ID}}
				break
			}
			if claim.World != m.world || claim.Body.Attachment == nil || claim.Archived {
				return Invalid
			}
			if claim.State == "taken" {
				result = receipt(claim)
				break
			}
			return prepareGrant(ctx, tx, claim)
		default:
			return Invalid
		}
		if err != nil {
			return err
		}
		result["unread_count"], err = m.unread()
		return err
	})
	if err != nil {
		return nil, err
	}
	if result == nil && (op == "TakeAttachment" || op == "Read") {
		result, err = s.redeem(ctx, claim)
		if err != nil {
			return nil, err
		}
		if op == "Read" {
			return object{"target_list": []int64{claim.ID}, "unread_count": result["unread_count"]}, nil
		}
	}
	return result, nil
}
