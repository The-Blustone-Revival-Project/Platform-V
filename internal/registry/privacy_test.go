// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"context"
	"fmt"
	"testing"
)

func TestOwnershipErasureScrubsRowsAndReceiptsButRetainsLogs(t *testing.T) {
	f := setup(t)
	f.role("2001")
	v := fields(71, "en")
	v.OwnerEmail = "private-owner@example.invalid"
	id := f.create("2001", v)
	var before int
	if e := f.store.db.QueryRow("SELECT count(*) FROM registry_audit").Scan(&before); e != nil {
		t.Fatal(e)
	}
	if e := f.service.EraseOwner(context.Background(), "2001"); e != nil {
		t.Fatal(e)
	}
	st := f.state()
	row := st.Servers[id]
	if !row.Erased || row.Owner != "" || row.OwnerEmail != "" || row.PublicURL != "" || len(row.ContactHistory) > 0 {
		t.Fatal(row)
	}
	var after int
	if e := f.store.db.QueryRow("SELECT count(*) FROM registry_audit").Scan(&after); e != nil || before != after {
		t.Fatal("audit logs were removed", e)
	}
	var receipts int
	if e := f.store.db.QueryRow("SELECT count(*) FROM registry_operations WHERE actor='2001' OR CAST(reply AS TEXT) LIKE '%private-owner@example.invalid%'").Scan(&receipts); e != nil || receipts != 0 {
		t.Fatal("identifying retry replies survived", e)
	}
	f.expect("1001", "PUT", fmt.Sprintf("servers/%d/disabled", id), map[string]bool{"disabled": false}, 410)
	if next := f.create("1001", fields(72, "en")); next == id {
		t.Fatal("erased server ID reused")
	}
}
