// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/mailbox"
	"blustone-platformv/internal/registry"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
)

type worldMailRequest struct {
	World    int32  `json:"server_id"`
	Audience string `json:"audience"`
	Name     string `json:"nickname"`
	Content  string `json:"content"`
	Start    int64  `json:"starts_at"`
	End      int64  `json:"ends_at"`
	Confirm  string `json:"confirm"`
}

func (h Handler) worldMail(w http.ResponseWriter, r *http.Request, actor, key string, raw []byte) {
	s, ctx := h.Service, r.Context()
	var v worldMailRequest
	fail := func(status int, reason string) { send(w, status, map[string]string{"error": reason}) }
	now := s.now().Unix()
	if decode(raw, &v) != nil || strings.TrimSpace(v.Content) == "" {
		fail(422, "invalid_mail")
		return
	}
	if v.World <= 0 || !mailbox.ValidOwnerContent(v.Content) ||
		(v.Start != 0 && v.Start <= now) || v.Start > 2147483647 || v.End > 2147483647 ||
		(v.Audience != "all" && v.Audience != "player" && v.Audience != "login") ||
		(v.Audience == "player") != (strings.TrimSpace(v.Name) != "") || len(v.Name) > 256 ||
		(v.Audience == "login" && v.End <= max(now, v.Start)) || (v.Audience != "login" && v.End != 0) {
		fail(422, "invalid_mail")
		return
	}
	if s.Registry == nil || s.Mail == nil {
		fail(503, "mail_unavailable")
		return
	}
	if s.Registry.AuthorizeValidator(ctx, v.World, actor) != nil {
		fail(403, "owner_required")
		return
	}
	sender, name, e := s.mailSender(ctx, actor)
	if e == sql.ErrNoRows {
		fail(403, "linked_sender_required")
		return
	}
	if e != nil {
		fail(503, "mail_unavailable")
		return
	}
	var pid uint32
	if v.Audience == "player" {
		var err error
		pid, err = s.worldRecipient(ctx, v.World, v.Name)
		if err == sql.ErrNoRows {
			fail(404, "player_unavailable")
			return
		}
		if err != nil {
			fail(503, "mail_unavailable")
			return
		}
	}
	confirm := v.Confirm
	v.Confirm = ""
	canonical, _ := json.Marshal([]any{"world-mail", actor, sender, name, pid, v})
	proof := digest(string(canonical))
	if confirm == "" {
		send(w, 200, map[string]any{"data": map[string]string{"confirm": proof, "content": v.Content, "sender": name}})
		return
	}
	if proof != confirm {
		fail(409, "preview_changed")
		return
	}
	id := digest("world-mail/" + actor + "/" + key)
	err := s.Mail.QueueWorldMail(ctx, mailbox.WorldMail{ID: id, Proof: proof, World: v.World, Owner: actor, Sender: sender, Content: v.Content, Recipient: pid, Start: max(now, v.Start), End: v.End})
	if err == mailbox.Invalid {
		fail(409, "mail_conflict")
		return
	}
	if err != nil {
		fail(503, "submission_unconfirmed")
		return
	}
	send(w, 200, map[string]any{"data": map[string]string{"state": "submitted", "job_id": id[:16]}})
}

// Only the verified Discord link selects a sender.
func (s *Service) mailSender(ctx context.Context, actor string) (uint32, string, error) {
	var id uint32
	var name string
	err := s.change(ctx, func(st *State, tx *sql.Tx) error {
		id = st.Links[actor].PVID
		return tx.QueryRowContext(ctx, `SELECT nickname FROM accounts WHERE pvid=? AND account_kind='player'
 AND nickname_confirmed=1 AND (frozen=0 OR resume_at<=?)`, id, s.now().Unix()).Scan(&name)
	})
	return id, name, err
}
func (s *Service) authorizeMail(ctx context.Context, world int32, owner string, sender uint32) error {
	if err := s.Registry.AuthorizeValidator(ctx, world, owner); err != nil {
		return err
	}
	id, _, err := s.mailSender(ctx, owner)
	if err == sql.ErrNoRows || err == nil && id != sender {
		return &registry.Fault{Status: 403, Code: "sender_changed", Message: "Sender unavailable"}
	}
	return err
}
