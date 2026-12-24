// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"blustone-platformv/internal/registry"
	"blustone-platformv/internal/webpages"
	"context"
)

func (h Handler) worldWebLinks(ctx context.Context, links registry.WebLinks, language string) ([]any, error) {
	support := ""
	if links["customer_service"] == "" && h.PVSupportURL != nil {
		var err error
		support, err = h.PVSupportURL(ctx)
		if err != nil {
			return nil, err
		}
	}
	if support == "" && h.WebOrigin != "" {
		support = h.WebOrigin + webpages.Page(language, "support")
	}
	rows := make([]any, 0, 5)
	for _, key := range registry.WebLinkKeys() {
		address := links[key]
		if key == "customer_service" && address == "" {
			address = support
		}
		// Emit all five keys, including empty addresses. The client upserts its
		// URL cache: omission would retain the previous world's destination.
		rows = append(rows, map[string]string{"url_key": key, "address": webpages.Address(address, language), "param_format": ""})
	}
	return rows, nil
}
