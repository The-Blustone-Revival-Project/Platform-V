// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestOwnerCapabilityDeclarations(t *testing.T) {
	f := setup(t)
	f.role("2001")
	f.role("3001")
	id := f.create("2001", fields(67, "en"))
	path := fmt.Sprintf("servers/%d", id)
	check := func(export, delete bool) {
		v := f.state().Servers[id]
		if v.SupportsExport != export || v.SupportsDeletion != delete {
			t.Fatal("incorrect capabilities", v.SupportsExport, v.SupportsDeletion)
		}
	}
	check(false, false)
	f.expect("3001", "PATCH", path, map[string]bool{"supports_export": true}, 403)
	f.change("2001", "PATCH", path, map[string]bool{"supports_export": true})
	check(true, false)
	f.change("1001", "PATCH", path, map[string]bool{"supports_deletion": true})
	check(true, true)
	f.change("2001", "PATCH", path, map[string]bool{"supports_export": false})
	check(false, true)
	f.change("1001", "PUT", path+"/owner", map[string]string{"discord_user_id": "3001"})
	check(false, true)
	f.change("3001", "PATCH", path, map[string]bool{"supports_export": true, "supports_deletion": false})
	f.change("1001", "PUT", path+"/owner", map[string]string{"discord_user_id": "2001"})
	check(true, false)
	var legacy Server
	if json.Unmarshal([]byte(`{"id":5}`), &legacy) != nil || !legacy.SupportsDeletion || legacy.SupportsExport {
		t.Fatal("legacy defaults")
	}
}
