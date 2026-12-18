// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"strings"
	"testing"
)

func TestDefaultProfilePublicURL(t *testing.T) {
	t.Setenv("DISCOVERY_FILE", "")
	t.Setenv("PROFILE_PUBLIC_URL", "")
	t.Setenv("DEFAULT_PROFILE_URL", "")
	t.Setenv("PLAYER_PUBLIC_URL", "")
	t.Setenv("ALLOW_INSECURE_HTTP", "")
	if _, e := defaultProfileURL(); e == nil {
		t.Fatal("missing image origin accepted")
	}
	t.Setenv("PLAYER_PUBLIC_URL", "https://accounts.example")
	if v, e := defaultProfileURL(); e != nil || v != "https://accounts.example/profiles/default-v1.png" {
		t.Fatal(v, e)
	}
	t.Setenv("DEFAULT_PROFILE_URL", "https://cdn.example/default.png")
	if v, e := defaultProfileURL(); e != nil || !strings.HasPrefix(v, "https://cdn.example/") {
		t.Fatal(v, e)
	}
	for _, v := range []string{"/relative.png", "http://cdn.example/a.png", "https://user:pass@cdn.example/a.png", "https://cdn.example/a.png?token=private"} {
		t.Setenv("DEFAULT_PROFILE_URL", v)
		if _, e := defaultProfileURL(); e == nil {
			t.Fatal("invalid profile URL accepted", v)
		}
	}
}
