// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"blustone-platformv/internal/exportsign"
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOfflineKeygenVerifyAndNoOverwrite(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "private.pem")
	pub := filepath.Join(dir, "public.pem")
	args := []string{"keygen", "-private-key", key, "-public-key", pub}
	if e := run(args); e != nil {
		t.Fatal(e)
	}
	first, _ := os.ReadFile(key)
	if e := run(args); e == nil {
		t.Fatal("existing key overwritten")
	}
	after, _ := os.ReadFile(key)
	if !bytes.Equal(first, after) {
		t.Fatal("key changed")
	}
	s, e := exportsign.LoadPrivate(first)
	if e != nil {
		t.Fatal(e)
	}
	original := []byte("{\n \"pvid\":123\n}\n")
	signed, e := s.Sign("https://pv.invalid", "id", time.Now(), original)
	if e != nil {
		t.Fatal(e)
	}
	input := filepath.Join(dir, "signed.json")
	output := filepath.Join(dir, "verified.json")
	_ = os.WriteFile(input, signed, 0600)
	verify := []string{"verify", "-in", input, "-public-key", pub, "-issuer", "https://pv.invalid", "-out", output}
	if e = run(verify); e != nil {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(output)
	if !bytes.Equal(got, []byte(`{"pvid":123}`)) {
		t.Fatal("extraction changed normalized content")
	}
	if e = run(verify); e == nil {
		t.Fatal("existing output overwritten")
	}
	_ = os.WriteFile(input, append(signed, []byte("tampered")...), 0600)
	if e = run([]string{"verify", "-in", input, "-public-key", pub}); e == nil {
		t.Fatal("tampered package accepted")
	}
	if e = run([]string{"import"}); e == nil {
		t.Fatal("unexpected import command")
	}
}
