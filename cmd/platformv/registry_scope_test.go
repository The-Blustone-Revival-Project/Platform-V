// SPDX-License-Identifier: GPL-3.0-only
package main

import "testing"

func TestRegistryStartupScopeAllowlist(t *testing.T) {
	for _, scope := range []string{"manage", "catalog", "validate", "notifications", "nickname_approve"} {
		if !validRegistryScope(scope) {
			t.Errorf("implemented scope rejected at startup: %s", scope)
		}
	}
	for _, scope := range []string{"", "admin", "*", "nickname_approve "} {
		if validRegistryScope(scope) {
			t.Errorf("unknown scope accepted: %q", scope)
		}
	}
}
