// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"testing"
	"time"
)

func TestRegistryAuditRetention(t *testing.T) {
	for _, input := range []string{"", "0", "-1h", "59m", "365d", "forever", "999999999999999h"} {
		if _, err := registryAuditRetention(input); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
	for input, want := range map[string]time.Duration{"8760h": 365 * 24 * time.Hour, "24h": 24 * time.Hour, "1h": time.Hour} {
		got, err := registryAuditRetention(input)
		if err != nil || got != want {
			t.Errorf("%q: %v %v", input, got, err)
		}
	}
}
