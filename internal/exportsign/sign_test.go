// SPDX-License-Identifier: GPL-3.0-only
package exportsign

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"testing"
	"time"
)

func testSigner(t *testing.T) (*Signer, ed25519.PublicKey) {
	t.Helper()
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	der, e := x509.MarshalPKCS8PrivateKey(key)
	if e != nil {
		t.Fatal(e)
	}
	s, e := LoadPrivate(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	if e != nil {
		t.Fatal(e)
	}
	return s, pub
}
func TestExactBytesAndTamperRejection(t *testing.T) {
	s, pub := testSigner(t)
	original := []byte("{\n \"pvid\": 123, \"name\": \"Test\", \"number\": 9007199254740993\n}\n")
	created := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	signed, e := s.Sign("https://pv.invalid", "request-1", created, original)
	if e != nil {
		t.Fatal(e)
	}
	meta, decoded, e := Verify(signed, pub, "https://pv.invalid")
	if e != nil || !bytes.Equal(original, decoded) || meta.ExportID != "request-1" || !meta.Created.Equal(created) || meta.KeyID != KeyID(pub) {
		t.Fatal("round trip failed", e)
	}
	var p Package
	_ = json.Unmarshal(signed, &p)
	for _, field := range []string{"payload", "signature", "protected"} {
		var changed map[string]string
		_ = json.Unmarshal(signed, &changed)
		changed[field] = "A" + changed[field]
		b, _ := json.Marshal(changed)
		if _, _, e = Verify(b, pub, ""); e == nil {
			t.Fatal("tamper accepted", field)
		}
	}
	var header map[string]any
	b, _ := base64.RawURLEncoding.DecodeString(p.Protected)
	_ = json.Unmarshal(b, &header)
	for _, field := range []string{"alg", "kid", "iss", "export_id", "export_created_at", "export_schema", "typ"} {
		var h map[string]any
		_ = json.Unmarshal(b, &h)
		h[field] = "tampered"
		raw, _ := json.Marshal(h)
		q := p
		q.Protected = base64.RawURLEncoding.EncodeToString(raw)
		raw, _ = json.Marshal(q)
		if _, _, e = Verify(raw, pub, ""); e == nil {
			t.Fatal("metadata tamper accepted", field)
		}
	}
	_, other := testSigner(t)
	if _, _, e = Verify(signed, other, ""); e == nil {
		t.Fatal("wrong key accepted")
	}
	if _, _, e = Verify(signed, pub, "https://different.invalid"); e == nil {
		t.Fatal("wrong issuer accepted")
	}
	dup := append([]byte(`{"payload":"different",`), signed[1:]...)
	if _, _, e = Verify(dup, pub, ""); e == nil {
		t.Fatal("duplicate field accepted")
	}
	if _, _, e = Verify(append(signed, []byte(" {}")...), pub, ""); e == nil {
		t.Fatal("trailing JSON accepted")
	}
	var pretty bytes.Buffer
	_ = json.Indent(&pretty, signed, "", "  ")
	if _, _, e = Verify(pretty.Bytes(), pub, ""); e != nil {
		t.Fatal("outer whitespace changed signature", e)
	}
	public, e := LoadPublic(s.PublicPEM())
	if e != nil || !bytes.Equal(pub, public) {
		t.Fatal(e)
	}
	if _, e = LoadPrivate(s.PublicPEM()); e == nil {
		t.Fatal("public key accepted as signer")
	}
	if _, e = LoadPublic(append(s.PublicPEM(), s.PublicPEM()...)); e == nil {
		t.Fatal("multiple keys accepted")
	}
}
