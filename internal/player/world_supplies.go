// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/nicknames"
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The worker compares this opaque binding with the currently authorized
// validator response. No Discord ID or nickname goes into a world job.
func supplyAuthority(world int32, owner string) string {
	return digest(fmt.Sprintf("world-supplies/%d/%s", world, owner))
}

var supplyRef = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")

type supplyRequest struct {
	Items    map[string]int `json:"items,omitempty"`
	Message  string         `json:"message"`
	World    int32          `json:"server_id"`
	Audience string         `json:"audience"`
	Name     string         `json:"nickname"`
	Fuel     int            `json:"fuel"`
	Free     int            `json:"free_manda"`
	Start    int64          `json:"starts_at"`
	End      int64          `json:"ends_at"`
	Confirm  string         `json:"confirm"`
}

func (v supplyRequest) valid(now int64) bool {
	if v.Audience == "catalog" {
		return v.World > 0 && v.Confirm == "" && v.Name == "" && v.Message == "" && v.Fuel == 0 && v.Free == 0 && len(v.Items) == 0 && v.Start == 0 && v.End == 0
	}
	if v.Start < 0 || v.Start > 2147483647 || v.End > 2147483647 || (v.Start != 0 && v.Start <= now) || (v.End != 0 && v.End <= max(v.Start, now)) {
		return false
	}
	if !validSupplyMessage(v.Message) || v.World <= 0 || v.Fuel < 0 || v.Fuel > 100000 || v.Free < 0 || v.Free > 100000 || (v.Fuel+v.Free == 0 && len(v.Items) == 0) || len(v.Items) > 20 {
		return false
	}
	switch v.Audience {
	case "login":
		return v.Name == "" && v.End > max(v.Start, now)
	case "all":
		return v.Name == ""
	case "player":
		return v.End == 0 && len(v.Name) <= 256 && nicknames.Key(v.Name) != ""
	}
	return false
}

func (h Handler) worldSupplies(w http.ResponseWriter, r *http.Request, actor, key string, body []byte) {
	var v supplyRequest
	s, ctx := h.Service, r.Context()
	fail := func(status int, reason string) { send(w, status, map[string]string{"error": reason}) }
	if decode(body, &v) != nil || !v.valid(s.now().Unix()) {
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
		var err error
		pid, err = s.worldRecipient(ctx, v.World, v.Name)
		if err == sql.ErrNoRows {
			fail(404, "save_unavailable")
			return
		}
		if err != nil {
			fail(503, "supply_unavailable")
			return
		}
	}
	exists, lifetime, catalog, err := s.Mail.SupplyPreview(ctx, v.World, actor, pid)
	if err != nil {
		fail(503, "supply_unavailable")
		return
	}
	if v.Audience == "catalog" {
		send(w, 200, map[string]any{"data": map[string]any{"items": catalog}})
		return
	}
	var pairs []string
	for id, n := range v.Items {
		if !supplyRef.MatchString(id) || catalog[id] == "" || n < 1 || n > 100000 {
			fail(422, "invalid_supply_item")
			return
		}
		pairs = append(pairs, fmt.Sprintf("%s:%d", id, n))
	}
	sort.Strings(pairs)
	items := strings.Join(pairs, ",")
	if pid != 0 && !exists {
		fail(404, "save_unavailable")
		return
	}
	if !(v.Audience == "all" && v.End != 0) && max(v.Start, v.End) > 2147483647-lifetime {
		fail(422, "invalid_supply")
		return
	}
	// Bind confirmation to the resolved account, including across a name change.
	authority := supplyAuthority(v.World, actor)
	proof := digest(items + "\x00" + v.Message + "\x00" + fmt.Sprintf("%s/%s/%d/%d/%d/%d/%d/%d", authority, v.Audience, pid, v.Fuel, v.Free, v.Start, v.End, lifetime))
	if v.Confirm == "" {
		send(w, 200, map[string]any{"data": map[string]any{"confirm": proof, "claim_seconds": lifetime}})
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
	job, err := s.submitSupply(ctx, v, pid, authority, key, lifetime, items)
	if err != nil {
		fail(503, "submission_unconfirmed")
		return
	}
	send(w, 200, map[string]any{"data": map[string]string{"job_id": job.ID, "state": "submitted"}})
}

func (s *Service) submitSupply(ctx context.Context, v supplyRequest, pid uint32, authority, key string, lifetime int64, items string) (queueReply, error) {
	world := fmt.Sprint(v.World)
	p := map[string]string{"message": v.Message, "type": "world.supply.v1", "server_id": world, "authority": authority, "audience": v.Audience,
		"starts_at": fmt.Sprint(v.Start), "ends_at": fmt.Sprint(v.End), "claim_seconds": fmt.Sprint(lifetime), "fuel": fmt.Sprint(v.Fuel), "free_manda": fmt.Sprint(v.Free), "pvid": fmt.Sprint(pid)}
	if items != "" {
		p["items"] = items
	}
	return s.Privacy.producer.call(ctx, "supply-world-"+world+"/submit", digest(authority+"/"+key), map[string]any{"payload": p, "ttl_seconds": 300, "max_attempts": 10})
}

// The native supply title is a single line. Exclude markup, format
// placeholders and invisible control characters.
func validSupplyMessage(text string) bool {
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > 48 || text != strings.TrimSpace(text) || strings.ContainsAny(text, "<>%") {
		return false
	}
	for _, r := range text {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

func (s *Service) worldRecipient(ctx context.Context, world int32, name string) (uint32, error) {
	var pid uint32
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT a.pvid FROM nickname_claims n JOIN accounts a USING(pvid)
 JOIN account_visits v USING(pvid) WHERE n.name_key=? AND a.nickname_confirmed=1 AND a.account_kind='player' AND v.server_id=?`, nicknames.Key(name), world).Scan(&pid)
	})
	return pid, err
}
