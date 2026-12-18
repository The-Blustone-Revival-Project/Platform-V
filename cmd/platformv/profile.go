// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"blustone-platformv/internal/avatar"
	"blustone-platformv/internal/discovery"
	"errors"
	"net/url"
	"os"
)

// The native image loader needs a public absolute URL. Guest-only deployments
// can use their discovery origin or explicitly host the same asset on a CDN.
func defaultProfileURL() (string, error) {
	value := os.Getenv("DEFAULT_PROFILE_URL")
	if value == "" {
		origin := os.Getenv("PROFILE_PUBLIC_URL")
		if origin == "" {
			origin = os.Getenv("PLAYER_PUBLIC_URL")
		}
		if origin == "" && os.Getenv("DISCOVERY_FILE") != "" {
			config, e := discovery.Load(os.Getenv("DISCOVERY_FILE"))
			if e != nil {
				return "", e
			}
			origin = config.PVURL
		}
		if origin == "" {
			return "", errors.New("public profile origin required")
		}
		base, e := url.Parse(origin)
		if e != nil {
			return "", e
		}
		base.Path = avatar.Path
		base.RawPath = ""
		value = base.String()
	}
	u, e := url.Parse(value)
	if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && (u.Scheme != "http" || os.Getenv("ALLOW_INSECURE_HTTP") != "true")) {
		return "", errors.New("invalid public profile URL")
	}
	return value, nil
}
