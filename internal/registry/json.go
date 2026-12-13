// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
)

func sortIDs(ids []int32) { slices.Sort(ids) }

// Walk tokens instead of unmarshalling a map (which silently accepts duplicate
// keys). Bounds also avoid pathological nesting in the private control API.
func uniqueJSON(body []byte) error {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	var walk func(int) error
	walk = func(depth int) error {
		if depth > 16 {
			return fail(400, "invalid_json", "JSON nesting too deep")
		}
		t, e := d.Token()
		if e != nil {
			return fail(400, "invalid_json", "Invalid JSON")
		}
		if delim, ok := t.(json.Delim); ok {
			switch delim {
			case '{':
				seen := map[string]bool{}
				for d.More() {
					k, e := d.Token()
					if e != nil {
						return fail(400, "invalid_json", "Invalid JSON")
					}
					key, ok := k.(string)
					if !ok || seen[key] {
						return fail(400, "invalid_json", "Duplicate JSON property")
					}
					seen[key] = true
					if e = walk(depth + 1); e != nil {
						return e
					}
				}
				_, e = d.Token()
				return e
			case '[':
				for d.More() {
					if e = walk(depth + 1); e != nil {
						return e
					}
				}
				_, e = d.Token()
				return e
			default:
				return fail(400, "invalid_json", "Invalid JSON")
			}
		}
		return nil
	}
	trim := bytes.TrimSpace(body)
	if len(trim) == 0 || trim[0] != '{' {
		return fail(400, "invalid_json", "Expected JSON object")
	}
	if e := walk(0); e != nil {
		return e
	}
	if _, e := d.Token(); e != io.EOF {
		return fail(400, "invalid_json", "Expected exactly one object")
	}
	return nil
}
