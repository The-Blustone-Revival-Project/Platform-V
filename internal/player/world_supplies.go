// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/nicknames"
	"context"
	"database/sql"
	"fmt"
	"net/http"
)

// The worker compares this opaque binding with the currently authorized
// validator response. No Discord ID or nickname goes into a world job.
func supplyAuthority(world int32, owner string) string {
	return digest(fmt.Sprintf("world-supplies/%d/%s", world, owner))
}

type supplyRequest struct {
	World    int32  `json:"server_id"`
	Audience string `json:"audience"`
	Name     string `json:"nickname"`
	Fuel     int    `json:"fuel"`
	Free     int    `json:"free_manda"`
	Confirm  string `json:"confirm"`
}

func (v supplyRequest) valid() bool {
	if v.World <= 0 || v.Fuel < 0 || v.Fuel > 100000 || v.Free < 0 || v.Free > 100000 || v.Fuel+v.Free == 0 {
		return false
	}
	switch v.Audience {
	case "all":
		return v.Name == ""
	case "player":
		return len(v.Name) <= 256 && nicknames.Key(v.Name) != ""
	}
	return false
}

func (h Handler) worldSupplies(w http.ResponseWriter, r *http.Request, actor, key string, body []byte) {
	var v supplyRequest
	s, ctx := h.Service, r.Context()
	fail := func(status int, reason string) { send(w, status, map[string]string{"error": reason}) }
	if decode(body, &v) != nil || !v.valid() {
		fail(422, "invalid_supply")
		return
	}
	if s.Privacy == nil || s.Registry == nil || s.Mail == nil {
		fail(503, "supply_unavailable")
		return
	}
	// A platform administrator cannot send on behalf of a different owner.
	if s.Registry.AuthorizeValidator(ctx, v.World, actor) != nil {
		fail(403, "owner_required")
		return
	}
	var pid uint32
	if v.Audience == "player" {
		err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `SELECT a.pvid FROM nickname_claims n JOIN accounts a USING(pvid)
 JOIN account_visits v USING(pvid) WHERE n.name_key=? AND a.nickname_confirmed=1 AND a.account_kind='player' AND v.server_id=?`, nicknames.Key(v.Name), v.World).Scan(&pid)
		})
		if err == sql.ErrNoRows {
			fail(404, "save_unavailable")
			return
		}
		if err != nil {
			fail(503, "supply_unavailable")
			return
		}
	}
	exists, err := s.Mail.SupplyPreview(ctx, v.World, actor, pid)
	if err != nil {
		fail(503, "supply_unavailable")
		return
	}
	if pid != 0 && !exists {
		fail(404, "save_unavailable")
		return
	}
	// Bind confirmation to the resolved account, including across a name change.
	authority := supplyAuthority(v.World, actor)
	proof := digest(fmt.Sprintf("%s/%s/%d/%d/%d", authority, v.Audience, pid, v.Fuel, v.Free))
	if v.Confirm == "" {
		send(w, 200, map[string]any{"data": map[string]string{"confirm": proof}})
		return
	}
	if proof != v.Confirm {
		fail(409, "preview_changed")
		return
	}
	if s.Registry.AuthorizeValidator(ctx, v.World, actor) != nil {
		fail(403, "owner_required")
		return
	}
	job, err := s.submitSupply(ctx, v, pid, authority, key)
	if err != nil {
		fail(503, "submission_unconfirmed")
		return
	}
	send(w, 200, map[string]any{"data": map[string]string{"job_id": job.ID, "state": "submitted"}})
}

func (s *Service) submitSupply(ctx context.Context, v supplyRequest, pid uint32, authority, key string) (queueReply, error) {
	world := fmt.Sprint(v.World)
	p := map[string]string{"type": "world.supply.v1", "server_id": world, "authority": authority, "audience": v.Audience,
		"fuel": fmt.Sprint(v.Fuel), "free_manda": fmt.Sprint(v.Free), "pvid": fmt.Sprint(pid)}
	return s.Privacy.producer.call(ctx, "supply-world-"+world+"/submit", digest(authority+"/"+key), map[string]any{"payload": p, "ttl_seconds": 300, "max_attempts": 10})
}
