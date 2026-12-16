// SPDX-License-Identifier: GPL-3.0-only
// Package avatar holds shared artwork independently of disposable user photos.
package avatar

import (
	"bytes"
	_ "embed"
	"net/http"
	"time"
)

const Path = "/profiles/default-v1.png"

// The recovered PNG is embedded read-only in the executable. It is never placed
// in PROFILE_DIR, renamed during refresh, or considered by per-account cleanup.
//
//go:embed default-profile.png
var picture []byte

func Serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "HEAD" {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("ETag", `"915a3178fa036c7859a39d6bb3b98a806c3aab6786919efc3bcc8f6243dca1e0"`)
	http.ServeContent(w, r, "default-profile.png", time.Time{}, bytes.NewReader(picture))
}
