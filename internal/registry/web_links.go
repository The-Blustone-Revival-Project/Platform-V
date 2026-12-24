// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"net/url"
	"slices"
	"strings"
)

// WebLinks are owner-managed browser destinations, never backend fetch targets.
// Platform account pages and policies deliberately cannot be overridden here.
type WebLinks map[string]string

func WebLinkKeys() []string {
	return []string{"notice", "community", "tip", "help_desk", "customer_service"}
}

func (links WebLinks) Validate() error {
	for key, address := range links {
		u, err := url.Parse(address)
		if !slices.Contains(WebLinkKeys(), key) || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.Opaque != "" || len(address) > 2048 || strings.ContainsAny(address, "\r\n\x00") {
			return fail(422, "invalid_web_link", "Use supported world web-link keys and absolute HTTP(S) URLs without credentials")
		}
	}
	return nil
}
