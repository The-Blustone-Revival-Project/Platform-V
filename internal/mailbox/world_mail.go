// SPDX-License-Identifier: GPL-3.0-only
package mailbox

import (
	"blustone-platformv/internal/registry"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"unicode"
)

// A nonzero recipient is a direct letter. Otherwise an end time identifies
// a login event. All other jobs target players present at distribution start.
type WorldMail struct {
	ID, Proof, Owner, Content string
	World                     int32
	Sender, Recipient         uint32
	Start, End                int64
}

func ValidOwnerContent(text string) bool {
	if !validText(text, 2000) || strings.ContainsAny(text, "<>") {
		return false
	}
	for _, r := range text {
		if r != '\n' && !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

func (s *Service) QueueWorldMail(ctx context.Context, j WorldMail) error {
	if j.Sender == 0 || j.World <= 0 || j.Owner == "" || !ValidOwnerContent(j.Content) || j.ID == "" || j.Proof == "" || j.Start <= 0 || j.End != 0 && (j.End <= j.Start || j.Recipient != 0) {
		return Invalid
	}
	raw, _ := json.Marshal(body{Owner: j.Owner, Text: j.Content})
	cipher, err := s.Store.SealMail(raw, "campaign:"+j.ID)
	if err != nil {
		return err
	}
	return s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		var proof string
		err := tx.QueryRowContext(ctx, "SELECT proof FROM world_mail_jobs WHERE id=?", j.ID).Scan(&proof)
		if err == nil {
			if proof != j.Proof {
				return Invalid
			}
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO world_mail_jobs(id,proof,world,sender,recipient,starts,ends,due,body)
 VALUES(?,?,?,?,nullif(?,0),?,?,?,?)`, j.ID, j.Proof, j.World, j.Sender, j.Recipient, j.Start, j.End, j.Start, cipher)
		return err
	})
}

// DeliverBatch writes normal inbox letters and advances the cursor atomically.
// No network or registry access while holding the inbox transaction.
func (s *Service) DeliverBatch(ctx context.Context, now int64, authorize func(context.Context, int32, string, uint32) error) (failure error) {
	var j WorldMail
	var cursor uint32
	var cipher []byte
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT id,world,sender,coalesce(recipient,0),starts,ends,cursor,body FROM world_mail_jobs
 WHERE body IS NOT NULL AND due<=? AND (ends<=? OR EXISTS(
 SELECT 1 FROM world_mail_logins l WHERE l.job=world_mail_jobs.id AND l.delivered=0)) ORDER BY due,id LIMIT 1`, now, now).Scan(&j.ID, &j.World, &j.Sender, &j.Recipient, &j.Start, &j.End, &cursor, &cipher)
	})
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() {
		if failure != nil {
			_ = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
				_, e := tx.ExecContext(ctx, "UPDATE world_mail_jobs SET due=? WHERE id=? AND due<=?", now+30, j.ID, now)
				return e
			})
		}
	}()
	raw, err := s.Store.OpenMail(cipher, "campaign:"+j.ID)
	if err != nil {
		return err
	}
	var msg body
	if err = json.Unmarshal(raw, &msg); err != nil {
		return err
	}
	auth := authorize(ctx, j.World, msg.Owner, j.Sender)
	var fault *registry.Fault
	revoked := errors.As(auth, &fault) && fault.Status == 403
	return s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		// Claim only this version. Concurrent workers and erased accounts are harmless.
		res, err := tx.ExecContext(ctx, "UPDATE world_mail_jobs SET due=? WHERE id=? AND cursor=? AND due<=? AND body IS NOT NULL", now+30, j.ID, cursor, now)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil
		}
		if auth != nil && !revoked {
			return nil
		}
		done := func() error {
			if _, e := tx.ExecContext(ctx, "DELETE FROM world_mail_logins WHERE job=?", j.ID); e != nil {
				return e
			}
			// Keep the opaque receipt for idempotent retries, never a second plaintext copy.
			_, e := tx.ExecContext(ctx, "UPDATE world_mail_jobs SET body=NULL,cursor=0 WHERE id=?", j.ID)
			return e
		}
		if revoked {
			return done()
		}
		const limit = 64
		var rows *sql.Rows
		switch {
		case j.End != 0:
			rows, err = tx.QueryContext(ctx, "SELECT pvid FROM world_mail_logins WHERE job=? AND delivered=0 ORDER BY pvid LIMIT ?", j.ID, limit)
		case j.Recipient != 0:
			rows, err = tx.QueryContext(ctx, "SELECT pvid FROM account_visits WHERE pvid=? AND server_id=?", j.Recipient, j.World)
		default:
			rows, err = tx.QueryContext(ctx, `SELECT v.pvid FROM account_visits v JOIN accounts a USING(pvid)
 WHERE v.server_id=? AND v.pvid>? AND v.first_at<=? AND a.account_kind='player' ORDER BY v.pvid LIMIT ?`, j.World, cursor, j.Start, limit)
		}
		if err != nil {
			return err
		}
		defer rows.Close()
		var ids []uint32
		for rows.Next() {
			var id uint32
			if err = rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			var blocked bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM social_edges WHERE kind='block' AND
 ((source_pvid=? AND target_pvid=?) OR (source_pvid=? AND target_pvid=?)))`, j.Sender, id, id, j.Sender).Scan(&blocked); err != nil {
				return err
			}
			if !blocked {
				if _, err = s.insert(ctx, tx, letter{World: j.World, From: j.Sender, To: id, Created: now, Body: body{Text: msg.Text}}, fmt.Sprintf("%s:%d", j.ID, id)); err != nil {
					return err
				}
			}
			if j.End != 0 {
				if _, err = tx.ExecContext(ctx, "UPDATE world_mail_logins SET delivered=1 WHERE job=? AND pvid=?", j.ID, id); err != nil {
					return err
				}
			}
			cursor = id
		}
		if len(ids) < limit && j.End <= now {
			return done()
		}
		_, err = tx.ExecContext(ctx, "UPDATE world_mail_jobs SET cursor=?,due=? WHERE id=?", cursor, now+1, j.ID)
		return err
	})
}
