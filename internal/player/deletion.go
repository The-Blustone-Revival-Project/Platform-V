// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
)

var errDeletionPending = errors.New("account_deletion_pending")
var errCancel = errors.New("cancellation_unavailable")

func scheduled(requests map[string]Request, id uint32) (Request, bool) {
	for _, r := range requests {
		if r.PVID == id && r.Kind == "deletion" && r.PVStatus == "scheduled" {
			return r, true
		}
	}
	return Request{}, false
}

// Keep the original moderation state separate. Cancelling deletion can never
// lift a pre-existing suspension. A guest retains the native login verifier
// for after cancellation, but no OTP, web grant or active session survives.
func (s *Service) scheduleDeletion(ctx context.Context, tx *sql.Tx, st *State, r *Request, frozen bool, resume sql.NullInt64) error {
	at := r.CreatedAt.Add(s.DeletionGrace)
	r.DeleteAt = &at
	r.PVStatus = "scheduled"
	r.PriorFrozen = frozen
	if resume.Valid {
		r.PriorResume = &resume.Int64
	}
	if r.Owner != "" {
		if e := s.Revoke(ctx, tx, st, r.Owner); e != nil {
			return e
		}
	} else {
		code, e := token()
		if e != nil {
			return e
		}
		r.CancelHash = digest(code)
		r.CancelCode = code
		if e = s.Store.SetCredentials(ctx, tx, r.PVID, nil); e != nil {
			return e
		}
	}
	if _, e := tx.ExecContext(ctx, "UPDATE accounts SET frozen=1,resume_at=NULL WHERE pvid=?", r.PVID); e != nil {
		return e
	}
	if r.Owner == "" {
		return nil
	}
	return s.noticeTx(ctx, tx, func(n *noticeState) error {
		return s.enqueue(ctx, tx, n, Notice{Recipient: r.Owner, PVID: r.PVID, Kind: "account_deletion_scheduled", ResumeAt: &at, Incident: r.ID})
	})
}

func (s *Service) cancelDeletion(ctx context.Context, tx *sql.Tx, st *State, actor, code string) error {
	for id, r := range st.Requests {
		if r.Kind != "deletion" || r.PVStatus != "scheduled" || r.DeleteAt == nil || !s.now().Before(*r.DeleteAt) {
			continue
		}
		if actor != "" {
			if r.Owner != actor || st.Links[actor].PVID != r.PVID {
				continue
			}
		} else if r.Owner != "" || len(code) != 43 || subtle.ConstantTimeCompare([]byte(r.CancelHash), []byte(digest(code))) != 1 {
			continue
		}
		if _, e := tx.ExecContext(ctx, "UPDATE accounts SET frozen=?,resume_at=?,credential_epoch=credential_epoch+1 WHERE pvid=?", r.PriorFrozen, r.PriorResume, r.PVID); e != nil {
			return e
		}
		r.PVStatus = "cancelled"
		r.CancelHash = ""
		r.PriorResume = nil
		r.PriorFrozen = false
		st.Requests[id] = r
		return nil
	}
	return errCancel
}

func (p Public) guestCancellation(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if r.Method != "POST" || r.Header.Get("Origin") != p.Service.PublicURL || "https://"+r.Host != p.Service.PublicURL || readBrowserJSON(w, r, &in) != nil || len(in.Code) != 43 {
		browserError(w, errBrowserInput)
		return
	}
	e := p.Service.change(r.Context(), func(st *State, tx *sql.Tx) error { return p.Service.cancelDeletion(r.Context(), tx, st, "", in.Code) })
	if e != nil {
		browserError(w, e)
		return
	}
	send(w, 200, map[string]bool{"cancelled": true})
}

// Re-read both the deadline and status under the same write transaction as
// erasure. Cancellation and a stale broker delivery cannot both succeed.
func (s *Service) commitScheduled(ctx context.Context, id string) error {
	servers, e := s.Servers(ctx)
	if e != nil {
		return e
	}
	return s.change(ctx, func(st *State, tx *sql.Tx) error {
		r := st.Requests[id]
		if r.PVStatus != "scheduled" || r.ID != id || r.Kind != "deletion" {
			return nil
		}
		if r.DeleteAt == nil || s.now().Before(*r.DeleteAt) {
			return errDeletionPending
		}
		if r.Owner != "" {
			if st.Links[r.Owner].PVID != r.PVID {
				return errCancel
			}
			if err := s.Registry.CanEraseOwner(ctx, r.Owner); err != nil {
				return err
			}
		}
		history, e := visits(ctx, tx, r.PVID)
		if e != nil {
			return e
		}
		var unknown bool
		if e = tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM account_coverage c WHERE c.pvid=a.pvid AND c.since<=a.created_at) FROM accounts a WHERE a.pvid=? AND a.frozen=1 AND a.resume_at IS NULL`, r.PVID).Scan(&unknown); e != nil {
			return e
		}
		if e = s.erasePlayer(ctx, tx, st, &r, history, unknown, servers); e != nil {
			return e
		}
		r.CancelHash = ""
		r.PriorResume = nil
		r.PriorFrozen = false
		st.Requests[id] = r
		return nil
	})
}

func (s *Service) erasePlayer(ctx context.Context, tx *sql.Tx, st *State, r *Request, history []Visit, coverageUnknown bool, servers registry.State) error {
	actor := r.Owner
	var e error
	if e = s.enqueueErasures(ctx, tx, r, actor, history, coverageUnknown, servers); e != nil {
		return e
	}
	// Keep permanent ID reservations. Remove credentials, linkage and PV visit
	// data atomically; minimal request records remain until configured expiry.
	for _, table := range []string{"chat_stats", "world_rankings", "world_records", "account_visits", "account_coverage", "accounts"} {
		if _, e = tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE pvid=?", r.PVID); e != nil {
			return e
		}
	}
	r.PVStatus = "pending"
	r.RegistryDone = actor == ""

	delete(st.Links, actor)
	return s.eraseNotices(ctx, tx, actor)
}

func (s *Service) finishLocalDeletions(ctx context.Context) error {
	var ids []string
	if e := s.change(ctx, func(st *State, _ *sql.Tx) error {
		for _, r := range st.Requests {
			if r.Kind == "deletion" && r.Job == "" && (r.PVStatus == "pending" || r.PVStatus == "scheduled" && r.DeleteAt != nil && !s.now().Before(*r.DeleteAt)) {
				ids = append(ids, r.ID)
			}
		}
		return nil
	}); e != nil {
		return e
	}
	var err error
	for _, id := range ids[:min(len(ids), 8)] {
		err = errors.Join(err, s.completeDeletion(ctx, id))
	}
	return err
}
