// SPDX-License-Identifier: GPL-3.0-only
// Package webpages maps native language codes to fixed static page paths.
package webpages

import "strings"

func Locale(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "ko":
		return "ko"
	case "ja":
		return "ja"
	case "zh", "zh-cn", "zh-hans":
		return "zh-CN"
	case "zh-hant", "zh-tw":
		return "zh-TW"
	default:
		return "en"
	}
}

func Page(locale, name string) string { return "/" + Locale(locale) + "/" + name + ".html" }

// Only an explicit operator-supplied placeholder is substituted. Custom URLs
// without it retain their existing meaning, including external maintenance sites.
func Address(template, locale string) string {
	return strings.ReplaceAll(template, "{locale}", Locale(locale))
}

func Native(locale string) string {
	switch Locale(locale) {
	case "zh-CN":
		return "zh"
	case "zh-TW":
		return "zh-hant"
	default:
		return Locale(locale)
	}
}
