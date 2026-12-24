// SPDX-License-Identifier: GPL-3.0-only
package player

import "blustone-platformv/internal/pushoptions"

func gamePreferenceView(rows []pushoptions.Option) map[string]any {
	return map[string]any{"options": rows, "discord_linked": true, "delivery_implemented": true}
}
