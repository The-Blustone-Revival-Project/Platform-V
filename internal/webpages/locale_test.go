// SPDX-License-Identifier: GPL-3.0-only
package webpages

import "testing"

func TestFixedLocalePaths(t *testing.T) {
	for input, want := range map[string]string{"en": "en", "ko": "ko", "ja": "ja", "zh": "zh-CN", "zh-hans": "zh-CN", "zh-CN": "zh-CN", "zh-hant": "zh-TW", "zh-TW": "zh-TW", "": "en", "../../elsewhere": "en", "https://bad.invalid": "en"} {
		if got := Locale(input); got != want {
			t.Fatalf("%q: %q", input, got)
		}
		if got := Page(input, "account"); got != "/"+want+"/account.html" {
			t.Fatal(got)
		}
		if got := Address("https://status.invalid/{locale}/maintenance.html", input); got != "https://status.invalid/"+want+"/maintenance.html" {
			t.Fatal(got)
		}
	}
	if Address("https://custom.invalid/status", "ja") != "https://custom.invalid/status" {
		t.Fatal("custom URL changed")
	}
}
