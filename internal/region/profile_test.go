// SPDX-License-Identifier: GPL-3.0-only
package region

import (
	"testing"
	"time"
)

func TestLocaleRequiresExplicitSupportedTerritory(t *testing.T) {
	for input, want := range map[string]string{"en_US": "US", "ja-JP": "JP", "zh_TW_#Hant": "TW", "zh-Hant-TW": "TW", "en": "", "es-419": "", "ja": "", "bogus": "", "en_VS": "", "": ""} {
		if got := Country(`{"locale":"` + input + `"}`); got != want {
			t.Errorf("%s: got %q want %q", input, got, want)
		}
	}
	if Country("malformed") != "" || Supported("VS") || len(Codes()) != 246 {
		t.Error("flag catalog")
	}
}

func TestCivilSupplyClock(t *testing.T) {
	for _, tc := range []struct {
		at, zone, open, reset string
		offset                int
	}{
		{"2027-03-14T05:15Z", "America/New_York", "2027-03-14T12:00Z", "2027-03-15T04:00Z", -18000},
		{"2027-11-07T04:30Z", "America/New_York", "2027-11-07T13:00Z", "2027-11-08T05:00Z", -14400},
		{"2027-01-02T23:00Z", "Asia/Kathmandu", "2027-01-03T02:15Z", "2027-01-03T18:15Z", 20700},
	} {
		parse := func(s string) time.Time {
			v, e := time.Parse("2006-01-02T15:04Z", s)
			if e != nil {
				t.Fatal(e)
			}
			return v
		}
		now := parse(tc.at)
		p := Profile{Mode: "automatic"}
		p.Choose("automatic", tc.zone, now)
		p.Started = true
		p.Choose("manual", "Europe/London", now)
		c := p.Clock(now)
		if c == nil || c.Offset != tc.offset || c.Ends[0] != parse(tc.open).Unix() || c.Ends[4] != parse(tc.reset).Unix() || p.Effective != c.Ends[4] || p.Pending != "Europe/London" {
			t.Fatal(tc, p, c)
		}
	}
	for _, s := range []string{"Local", "", "../UTC", "/etc/localtime", "UTC+09:00", "right/UTC", "Antarctica/Atlantis"} {
		if ValidZone(s) {
			t.Errorf("accepted %q", s)
		}
	}
}
