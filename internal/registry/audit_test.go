// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"
)

func TestAuditRetentionBoundaryAndErasure(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.role("2001")
	f.create("2001", fields(85, "en"))
	if err := f.service.EraseOwner(ctx, "2001"); err != nil {
		t.Fatal(err)
	}
	cutoff := f.now.Add(-DefaultAuditRetention)
	for _, at := range []time.Time{cutoff.Add(-time.Second), cutoff, cutoff.Add(time.Second)} {
		if _, err := f.store.db.Exec("INSERT INTO registry_audit(at,actor,action,target,revision) VALUES(?,?,?,?,?)", at.Unix(), "2001", "server.update", "1", 1); err != nil {
			t.Fatal(err)
		}
	}
	before := f.state().Revision
	removed, err := f.store.PurgeAudit(ctx, cutoff)
	if err != nil || removed != 2 {
		t.Fatalf("removed=%d err=%v", removed, err)
	}
	var count int
	if err := f.store.db.QueryRow("SELECT count(*) FROM registry_audit WHERE actor='2001'").Scan(&count); err != nil || count < 2 {
		t.Fatalf("unexpired erased-owner history lost: count=%d err=%v", count, err)
	}
	if f.state().Revision != before {
		t.Fatal("cleanup changed registry revision")
	}
	removed, err = f.store.PurgeAudit(ctx, f.now.Add(time.Second))
	if err != nil || removed == 0 {
		t.Fatalf("expired history survived: %d %v", removed, err)
	}
}

func TestAuditCleanupUsesConfiguredRetention(t *testing.T) {
	f := setup(t)
	f.role("2001")
	f.service.AuditRetention = 2 * time.Hour
	f.now = f.now.Add(3 * time.Hour)
	f.service.cleanAudit(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	var count int
	if err := f.store.db.QueryRow("SELECT count(*) FROM registry_audit").Scan(&count); err != nil || count != 0 {
		t.Fatalf("cleanup: count=%d err=%v", count, err)
	}
}
