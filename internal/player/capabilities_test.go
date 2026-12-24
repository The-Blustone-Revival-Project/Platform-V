// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"context"
	"database/sql"
	"testing"
)

func TestIndependentWorldCapabilities(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	enableMessages(t, s)
	worlds, e := s.Servers(ctx)
	if e != nil {
		t.Fatal(e)
	}
	v := worlds.Servers[4]
	v.SupportsDeletion = false
	worlds.Servers[4] = v
	v = worlds.Servers[8]
	v.SupportsExport = false
	worlds.Servers[8] = v
	history := []Visit{{ServerID: 4}, {ServerID: 8}}
	c, e := s.planExport(s.now(), history, false, worlds)
	if e != nil || c.Parts[1].Status != "pending" || c.Parts[2].Status != "unsupported" {
		t.Fatal("wrong export routing", e)
	}
	r := Request{ID: "test", PVID: 321}
	if e = s.change(ctx, func(_ *State, tx *sql.Tx) error { return s.enqueueErasures(ctx, tx, &r, "", history, false, worlds) }); e != nil {
		t.Fatal(e)
	}
	if len(r.Services) != 2 || r.Services[0].Reason != "deletion_unsupported" || r.Services[0].Status != "blocked" {
		t.Fatal("missing follow-up", r.Services)
	}
	if msgs, e := outboxFor(s, "game"); e != nil || len(msgs) != 0 {
		t.Fatal("disclosed to unsupported server")
	}
	if msgs, e := outboxFor(s, "other"); e != nil || len(msgs) != 1 {
		t.Fatal("missing supported erasure")
	}
	delete(s.Messages.Services, "game")
	c, e = s.planExport(s.now(), history, false, worlds)
	if e != nil || c.Parts[1].Status != "unsupported" {
		t.Fatal("declaration bypassed provisioning")
	}
}
