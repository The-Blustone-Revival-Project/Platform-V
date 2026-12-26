// SPDX-License-Identifier: GPL-3.0-only
package registry

// FilterWorlds preserves published order and localizations. A recommendation
// that belongs to another title falls back to the first listed world here.
func (c Catalog) FilterWorlds(allow func(int32) bool) Catalog {
	out := Catalog{Rows: []CatalogRow{}, Names: []CatalogName{}, Options: []Option{}}
	included := map[int32]bool{}
	for _, r := range c.Rows {
		if allow(r.ID) {
			out.Rows = append(out.Rows, r)
			included[r.ID] = true
		}
	}
	for _, n := range c.Names {
		if included[n.ID] {
			out.Names = append(out.Names, n)
		}
	}
	for _, o := range c.Options {
		if o.Key != "recommend_server" {
			out.Options = append(out.Options, o)
		}
	}
	if len(out.Rows) > 0 {
		id := out.Rows[0].ID
		if c.Recommended != nil && included[*c.Recommended] {
			id = *c.Recommended
		}
		out.Recommended = &id
		out.Options = append(out.Options, Option{"recommend_server", id})
	}
	return out
}
