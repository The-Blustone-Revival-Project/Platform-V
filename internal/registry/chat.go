// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ChatURLs are literal socket destinations. The stock client sends its
// access token on upgrade, so only PV owners may approve these endpoints.
type ChatURLs map[string]string

func ChatKeys() []string { return []string{"new_chat", "guild_chat", "chat_whole"} }

// Keep to the native parser's common subset. No userinfo, IPv6 literals,
// templates, escapes, queries or fragments. Hosts can be DNS names or IPv4.
var chatAddress = regexp.MustCompile(`^ws://[a-zA-Z0-9.-]+(:[0-9]{1,5})?(/[a-zA-Z0-9._~/-]*)?$`)
var chatLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func validChatAddress(address string) bool {
	if len(address) >= 128 || !chatAddress.MatchString(address) {
		return false
	}
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	for _, label := range strings.Split(u.Hostname(), ".") {
		if !chatLabel.MatchString(label) {
			return false
		}
	}
	if u.Port() != "" {
		port, err := strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || port == 0 {
			return false
		}
	}
	return true
}

func (urls ChatURLs) Validate() error {
	for key, address := range urls {
		if !slices.Contains(ChatKeys(), key) || !validChatAddress(address) {
			return fail(422, "invalid_chat_url", "Use a supported chat key and a ws://host[:port][/path] address under 128 bytes")
		}
	}
	return nil
}
