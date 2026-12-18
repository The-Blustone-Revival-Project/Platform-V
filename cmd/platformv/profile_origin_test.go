// SPDX-License-Identifier: GPL-3.0-only
package main

import "testing"

func TestSeparateDefaultProfileOrigin(t *testing.T) {
	t.Setenv("DEFAULT_PROFILE_URL", "")
	t.Setenv("PLAYER_PUBLIC_URL", "https://web.example")
	t.Setenv("PROFILE_PUBLIC_URL", "https://profiles.example")
	if v, e := defaultProfileURL(); e != nil || v != "https://profiles.example/profiles/default-v1.png" {
		t.Fatal(v, e)
	}
}
