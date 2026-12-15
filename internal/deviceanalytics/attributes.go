// SPDX-License-Identifier: GPL-3.0-only
package deviceanalytics

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

type attributes map[string]string

// Never store free-form strings. These fixed, independent dimensions have no
// model names, exact versions, locales, installed packs or joint fingerprints.
func normalize(raw string) (attributes, bool) {
	if len(raw) > 4096 {
		return nil, false
	}
	var v map[string]string
	if json.Unmarshal([]byte(raw), &v) != nil || v == nil {
		return nil, false
	}
	a := attributes{"os_family": "other", "manufacturer": "other", "language": "other", "screen": "unknown", "network": "unknown"}
	os := strings.ToLower(v["os_type"])
	if strings.Contains(os, "android") {
		a["os_family"] = "android"
	} else if os == "ios" || strings.Contains(os, "iphone") || strings.Contains(os, "ipad") {
		a["os_family"] = "ios"
	}
	model := strings.ToLower(strings.TrimSpace(v["device_model"]))
	for _, brand := range []string{"samsung", "google", "xiaomi", "oppo", "vivo", "huawei", "sony"} {
		if strings.HasPrefix(model, brand) {
			a["manufacturer"] = brand
			break
		}
	}
	if a["os_family"] == "ios" {
		a["manufacturer"] = "apple"
	}
	switch v["lang"] {
	case "en", "ko", "ja", "zh", "zh-hant":
		a["language"] = v["lang"]
	}
	switch strings.ToLower(v["net_type"]) {
	case "wifi", "1":
		a["network"] = "wifi"
	case "wwan", "cellular", "2":
		a["network"] = "cellular"
	}
	parts := strings.Split(strings.ToLower(v["resolution"]), "x")
	if len(parts) == 2 {
		w, e := strconv.Atoi(parts[0])
		h, f := strconv.Atoi(parts[1])
		if e == nil && f == nil && w > 0 && h > 0 && w <= 20000 && h <= 20000 {
			short := min(w, h)
			switch {
			case short < 720:
				a["screen"] = "below_720"
			case short < 1080:
				a["screen"] = "720_to_1079"
			default:
				a["screen"] = "1080_or_more"
			}
		}
	}
	return a, true
}

// A row is one released category datapoint, timestamped at the period end.
type Row struct {
	PeriodStart time.Time `json:"period_start"`
	PeriodEnd   time.Time `json:"period_end"`
	Period      string    `json:"period"`
	Minimum     int       `json:"minimum"`
	Dimension   string    `json:"dimension"`
	Category    string    `json:"category"`
	Count       int       `json:"count"`
}
