// SPDX-License-Identifier: GPL-3.0-only
package registry

import "testing"

func TestPerGameDirectory(t *testing.T) {
	id := int32(4)
	c := Catalog{Rows: []CatalogRow{{ID: 4}, {ID: 7}, {ID: 2}}, Names: []CatalogName{{ID: 4}, {ID: 7}, {ID: 2}}, Recommended: &id, Options: []Option{{"recommend_server", 4}}}
	out := c.FilterWorlds(func(i int32) bool { return i != 4 })
	if len(out.Rows) != 2 || len(out.Names) != 2 || out.Names[0].ID != 7 || *out.Recommended != 7 || out.Options[0].Value != 7 || *c.Recommended != 4 {
		t.Fatal("wrong title catalog")
	}
	empty := c.FilterWorlds(func(int32) bool { return false })
	if len(empty.Rows) != 0 || empty.Recommended != nil || len(empty.Options) != 0 {
		t.Fatal("leaked recommendation")
	}
}
