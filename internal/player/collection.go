// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"time"
)

// Internal routing keys stay in the encrypted request, outside the signed document.
type Collection struct {
	Deadline          time.Time
	Started           bool
	IncompleteHistory bool
	Parts             []ExportPart
}

func lifecycleRoute(role string, id int32) string { return role + "-world-" + strconv.Itoa(int(id)) }

type ExportPart struct {
	Role                       string `json:",omitempty"`
	GameChat                   bool
	ID, Recipient, Job, Status string
	World                      int32
	Data                       json.RawMessage
}

func (s *Service) planExport(now time.Time, history []Visit, unknown bool, servers registry.State) (*Collection, error) {
	window := s.ExportWindow
	if window == 0 {
		window = 5 * time.Minute
	}
	c := &Collection{Deadline: now.Add(window).Truncate(time.Millisecond), IncompleteHistory: unknown}
	ids := []int32{0} // Chat, followed by each distinct visited world.
	seen := map[int32]bool{0: true}
	for _, v := range history {
		if !seen[v.ServerID] {
			ids = append(ids, v.ServerID)
			seen[v.ServerID] = true
		}
	}
	for _, id := range ids {
		part := ExportPart{World: id, Status: "unsupported"}
		if s.Messages == nil {
			c.Parts = append(c.Parts, part)
			continue
		}
		for name, sub := range s.Messages.Services {
			// Chat has no registration record. A world declares support in
			// its record and still needs its own provisioned service identity.
			world := servers.Servers[id]
			if (id == 0 && sub.Kind == "chat" && sub.Exports) || (id > 0 && world.SupportsExport && !world.Erased && part.matches(sub)) {
				key, err := token()
				if err != nil {
					return nil, err
				}
				part.ID = key
				part.Recipient = name
				part.Status = "pending"
				break
			}
		}
		c.Parts = append(c.Parts, part)
	}
	if s.Messages != nil {
		for name, sub := range s.Messages.Services {
			if sub.Kind == "world-service" && sub.Exports && seen[sub.Servers[0]] {
				key, err := token()
				if err != nil {
					return nil, err
				}
				c.Parts = append(c.Parts, ExportPart{Role: sub.Role, World: sub.Servers[0], Recipient: name, ID: key, Status: "pending"})
			}
			if sub.Kind == "game-chat" && sub.Exports {
				key, err := token()
				if err != nil {
					return nil, err
				}
				c.Parts = append(c.Parts, ExportPart{GameChat: true, Recipient: name, ID: key, Status: "pending"})
			}
		}
	}
	sort.SliceStable(c.Parts, func(i, j int) bool {
		a, b := c.Parts[i], c.Parts[j]
		if a.Role != b.Role {
			return a.Role < b.Role
		}
		return a.Role != "" && a.World < b.World
	})
	return c, nil
}

// The final write and signature are a single transaction. No network calls here.
func (s *Service) finalizeExport(st *State, r *Request) error {
	if r.PVStatus != "pending" || r.Kind != "export" {
		return nil
	}
	if s.ExportSigner == nil || len(r.Export) == 0 || st.Links[r.Owner].PVID != r.PVID {
		return errors.New("snapshot unavailable")
	}
	data := r.Export
	if c := r.Collection; c != nil {
		now := s.now()
		complete := !c.IncompleteHistory
		parts := []map[string]any{}
		for i := range c.Parts {
			p := &c.Parts[i]
			if p.Status == "pending" {
				if now.Before(c.Deadline) {
					return nil
				}
				p.Status = "expired"
			}
			item := map[string]any{"status": p.Status, "service": "chat"}
			if p.GameChat {
				item["service"] = "game-chat"
			} else if p.World != 0 {
				item["service"] = "world"
				if p.Role != "" {
					item["service"] = "world-service"
					item["role"] = p.Role
				}
				item["server_id"] = p.World
			}
			if p.Status == "completed" {
				item["data"] = p.Data
			} else {
				complete = false
			}
			parts = append(parts, item)
		}
		var err error
		data, err = json.Marshal(map[string]any{"export_version": 1, "generated_at": now, "complete": complete, "server_history_complete": !c.IncompleteHistory, "platform": r.Export, "contributions": parts})
		if err != nil {
			return err
		}
	}
	signed, err := s.ExportSigner.Archive(s.PublicURL, r.ID, r.CreatedAt, s.now(), data)
	if err != nil {
		return err
	}
	r.SignedExport = signed
	r.Export = nil // Only pending requests need the uncompressed platform snapshot.
	r.PVStatus = "completed"
	if r.Collection != nil {
		for i := range r.Collection.Parts {
			r.Collection.Parts[i].Data = nil
		}
	}
	return nil
}
func (s *Service) expireExports(ctx context.Context) error {
	return s.change(ctx, func(st *State, _ *sql.Tx) error {
		for id, r := range st.Requests {
			if r.Collection != nil && r.PVStatus == "pending" && !s.now().Before(r.Collection.Deadline) {
				if err := s.finalizeExport(st, &r); err != nil {
					return err
				}
				st.Requests[id] = r
			}
		}
		return nil
	})
}

var partClosed = errors.New("unknown or closed contribution")

func (s *Service) updatePart(ctx context.Context, id string, fn func(*Collection, *ExportPart) error) error {
	if len(id) != 43 {
		return partClosed
	}
	return s.change(ctx, func(st *State, _ *sql.Tx) error {
		for k, r := range st.Requests {
			c := r.Collection
			if c == nil || !c.Started {
				continue
			}
			for i := range c.Parts {
				p := &c.Parts[i]
				if p.ID != id {
					continue
				}
				if !s.now().Before(c.Deadline) {
					return partClosed
				}
				if err := fn(c, p); err != nil {
					return err
				}
				if err := s.finalizeExport(st, &r); err != nil {
					return err
				}
				st.Requests[k] = r
				return nil
			}
		}
		return partClosed
	})
}
func (h ServiceMessageHandler) contribute(w http.ResponseWriter, r *http.Request, recipient string) {
	var body struct {
		ID     string          `json:"part_id"`
		Status string          `json:"status"`
		Data   json.RawMessage `json:"data"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil || !registry.ValidJSON(raw) || decode(raw, &body) != nil ||
		!((body.Status == "completed" && len(body.Data) > 0 && body.Data[0] == '{') || ((body.Status == "declined" || body.Status == "too_large") && len(body.Data) == 0)) {
		w.WriteHeader(400)
		return
	}
	err = h.Service.updatePart(r.Context(), body.ID, func(c *Collection, p *ExportPart) error {
		sub := h.Service.Messages.Services[recipient]
		if p.Recipient != recipient || (p.World == 0 && !sub.Exports) || !p.matches(sub) {
			return partClosed
		}
		if p.Status != "pending" {
			if p.Status == body.Status {
				return nil
			}
			return partClosed
		}
		total := len(body.Data)
		for _, existing := range c.Parts {
			total += len(existing.Data)
		}
		if total > 4<<20 {
			p.Status = "too_large"
		} else {
			p.Status = body.Status
			p.Data = body.Data
		}
		return nil
	})
	if errors.Is(err, partClosed) {
		send(w, 410, map[string]string{"error": "closed"})
		return
	}
	if err != nil {
		w.WriteHeader(503)
		return
	}
	send(w, 200, map[string]bool{"accepted": true})
}
func (p ExportPart) matches(sub MessageService) bool {
	if p.Role != "" {
		return sub.Kind == "world-service" && sub.Role == p.Role && sub.Exports && len(sub.Servers) == 1 && sub.Servers[0] == p.World
	}
	if p.GameChat {
		return sub.Kind == "game-chat"
	}
	return (p.World == 0 && sub.Kind == "chat") || (sub.Kind == "game" && len(sub.Servers) == 1 && sub.Servers[0] == p.World)
}
func (s *Service) collectExports(ctx context.Context) error {
	client := s.Privacy.export
	// Successful workers upload first. A terminal event without a stored
	// contribution cannot turn an omitted payload into a successful export.
	for range 16 {
		j, e := client.call(ctx, "export-results/claim", "", map[string]int{"lease_seconds": 60})
		if e != nil {
			return e
		}
		if j.ID == "" {
			break
		}
		if j.Payload["type"] != "job.terminal.v1" {
			return errors.New("invalid completion")
		}
		e = s.updatePart(ctx, j.Payload["correlation_id"], func(_ *Collection, p *ExportPart) error {
			if p.Job != "" && p.Job != j.Payload["job_id"] {
				return partClosed
			}
			if p.Status == "pending" {
				switch j.Payload["outcome"] {
				case "expired", "cancelled", "failed":
					p.Status = j.Payload["outcome"]
				default:
					p.Status = "failed"
				}
			}
			return nil
		})
		if e != nil && !errors.Is(e, partClosed) {
			return e
		}
		if _, e = client.call(ctx, "export-results/jobs/"+j.ID+"/ack", "", map[string]string{"lease": j.Lease}); e != nil {
			return e
		}
	}
	type submission struct {
		queue, key string
		body       map[string]any
	}
	var batch []submission
	err := s.change(ctx, func(st *State, _ *sql.Tx) error {
		for _, r := range st.Requests {
			c := r.Collection
			if c == nil || !c.Started || r.PVStatus != "pending" || !s.now().Before(c.Deadline) {
				continue
			}
			for _, p := range c.Parts {
				sub := s.Messages.Services[p.Recipient]
				if p.Status != "pending" || p.Job != "" || (p.World == 0 && !sub.Exports) || !p.matches(sub) {
					continue
				}
				name := "export-chat"
				payload := map[string]string{"type": "chat.export.v1", "part_id": p.ID, "discord_user_id": r.Owner}
				if p.GameChat {
					name = "export-game-chat"
					payload = map[string]string{"type": "game_chat.export.v1", "part_id": p.ID, "pvid": strconv.FormatUint(uint64(r.PVID), 10)}
				} else if p.Role != "" {
					name = "export-" + lifecycleRoute(p.Role, p.World)
					payload = map[string]string{"type": p.Role + ".export.v1", "part_id": p.ID, "pvid": strconv.FormatUint(uint64(r.PVID), 10)}
				} else if p.World != 0 {
					name = "export-world-" + strconv.Itoa(int(p.World))
					payload = map[string]string{"type": "world.export.v1", "part_id": p.ID, "pvid": strconv.FormatUint(uint64(r.PVID), 10)}
				}
				batch = append(batch, submission{name, p.ID, map[string]any{"payload": payload, "expires_at": c.Deadline, "completion_queue": "export-results", "correlation_id": p.ID}})
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, v := range batch[:min(16, len(batch))] {
		j, e := client.call(ctx, v.queue+"/submit", v.key, v.body)
		if e == nil {
			e = s.updatePart(ctx, v.key, func(_ *Collection, p *ExportPart) error { p.Job = j.ID; return nil })
		}
		if e != nil && !errors.Is(e, partClosed) {
			err = errors.Join(err, e)
		}
	}
	return err
}
