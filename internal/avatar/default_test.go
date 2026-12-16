// SPDX-License-Identifier: GPL-3.0-only
package avatar

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"os"
	"testing"
)

func TestRecoveredSharedAvatar(t *testing.T) {
	want := "915a3178fa036c7859a39d6bb3b98a806c3aab6786919efc3bcc8f6243dca1e0"
	w := httptest.NewRecorder()
	Serve(w, httptest.NewRequest("GET", Path, nil))
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || fmt.Sprintf("%x", sha256.Sum256(w.Body.Bytes())) != want {
		t.Fatal("recovered image changed")
	}
	static, e := os.ReadFile("../../web/site/profiles/default-v1.png")
	if e != nil || !bytes.Equal(static, w.Body.Bytes()) {
		t.Fatal("static and embedded default differ", e)
	}
	head := httptest.NewRecorder()
	Serve(head, httptest.NewRequest("HEAD", Path, nil))
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != "996" {
		t.Fatal(head.Code, head.Header())
	}
	r := httptest.NewRequest("GET", Path, nil)
	r.Header.Set("If-None-Match", w.Header().Get("ETag"))
	cached := httptest.NewRecorder()
	Serve(cached, r)
	if cached.Code != 304 {
		t.Fatal(cached.Code)
	}
}
