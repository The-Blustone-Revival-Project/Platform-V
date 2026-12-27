// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"fmt"
	"strings"
	"testing"
)

func TestChatRegistration(t *testing.T) {
	f := setup(t)
	f.role("2002")
	v := fields(1, "en")
	v.ChatURLs = ChatURLs{"new_chat": "ws://chat.example:9080/social", "guild_chat": "ws://chat.example/guild"}
	f.expect("2002", "POST", "servers", v, 403)
	id := f.create("1001", v)
	path := fmt.Sprintf("servers/%d", id)
	f.change("1001", "PUT", path+"/owner", map[string]string{"discord_user_id": "2002"})
	patch := `{"chat_urls":{"guild_chat":null,"chat_whole":"ws://chat.example/whole"}}`
	f.expect("2002", "PATCH", path, patch, 403)
	f.service.ApprovedChat = map[int32]ChatURLs{id: {"new_chat": "ws://chat.example/social"}}
	f.change("2002", "PATCH", path, `{"chat_urls":{"new_chat":"ws://chat.example/social"}}`)
	f.expect("2002", "PATCH", path, `{"chat_urls":{"new_chat":"ws://untrusted.example/social"}}`, 403)
	f.expect("1001", "PATCH", path, `{"chat_urls":{"unknown":null}}`, 422)
	f.expect("1001", "PATCH", path, `{"chat_urls":{"new_chat":"https://chat.example"}}`, 422)
	f.change("1001", "PATCH", path, patch)
	urls := f.state().Servers[id].ChatURLs
	if len(urls) != 2 || urls["new_chat"] != "ws://chat.example/social" || urls["chat_whole"] != "ws://chat.example/whole" {
		t.Fatal(urls)
	}
}

func TestNativeSocketAddress(t *testing.T) {
	limit := "ws://a/" + strings.Repeat("x", 120)
	for _, v := range []string{limit, "ws://example.org", "ws://127.0.0.1:65535/chat"} {
		if !validChatAddress(v) {
			t.Error(v)
		}
	}
	for _, v := range []string{limit + "x", "", "wss://chat.example", "ws://bad..host", "ws://a:0", "ws://a:65536", "ws://a?x", "ws://a/#x", "ws://u@a", "ws://a/\r\n", "ws://a/{locale}"} {
		if validChatAddress(v) {
			t.Error(v)
		}
	}
}
