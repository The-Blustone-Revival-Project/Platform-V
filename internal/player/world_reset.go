// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strconv"
)

type resetOption struct {
	ID   int32  `json:"server_id"`
	Name string `json:"name"`
}
type resetList struct {
	PVID   uint32        `json:"pvid"`
	Worlds []resetOption `json:"worlds"`
}

// Resolve again at confirmation. Never trust a Discord option as proof of a
// visit, current account ownership or a world's willingness to erase saves.
func (s *Service) resetWorlds(ctx context.Context, actor string) (resetList, error) {
	link, err := s.Linked(ctx, actor)
	out := resetList{link.PVID, []resetOption{}}
	if err != nil {
		return out, err
	}
	if s.Privacy == nil || s.Registry == nil {
		return out, nil
	}
	stats, err := s.Statistics(ctx, link.PVID)
	if err != nil {
		return out, err
	}
	for _, visit := range stats.WorldTimeline {
		v, ok, e := s.Registry.Resolve(ctx, visit.ServerID)
		if e != nil {
			return out, e
		}
		if ok && v.SupportsReset && len(v.Languages) > 0 {
			out.Worlds = append(out.Worlds, resetOption{v.ID, v.Localizations[v.Languages[0]].Name})
		}
	}
	return out, nil
}
func (h Handler) requestReset(w http.ResponseWriter, r *http.Request, actor, key string, body []byte) {
	var req struct {
		ID   int32  `json:"server_id"`
		PVID uint32 `json:"confirm_pvid"`
	}
	if decode(body, &req) != nil || req.ID <= 0 || req.PVID == 0 {
		send(w, 422, map[string]string{"error": "invalid_confirmation"})
		return
	}
	out, err := h.Service.resetWorlds(r.Context(), actor)
	if err != nil {
		failure(w, err)
		return
	}
	for _, v := range out.Worlds {
		if v.ID != req.ID || req.PVID != out.PVID {
			continue
		}
		world := strconv.Itoa(int(req.ID))
		digest := sha256.Sum256([]byte(fmt.Sprintf("reset/%s/%d/%d/%s", actor, out.PVID, v.ID, key)))
		job, e := h.Service.Privacy.producer.call(r.Context(), "fixture-reset-world-"+world+"/submit", fmt.Sprintf("%x", digest), map[string]any{"ttl_seconds": 300, "payload": map[string]string{"type": "fixture.reset.v1", "server_id": world, "pvid": fmt.Sprint(out.PVID)}})
		if e != nil {
			send(w, 503, map[string]string{"error": "submission_unconfirmed"})
			return
		}
		send(w, 200, map[string]any{"data": map[string]any{"server_id": v.ID, "job_id": job.ID, "state": "submitted"}})
		return
	}
	send(w, 409, map[string]string{"error": "reset_unavailable"})
}
