// SPDX-License-Identifier: GPL-3.0-only
// Package exportsign signs readable JSON exports and verifies historical JWS exports.
// It attests provenance and bytes, not eligibility for recovery or import.
package exportsign

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"time"
)

const MaxPackageBytes = 32 << 20

type Package struct {
	Protected string          `json:"protected"`
	Payload   json.RawMessage `json:"payload"`
	Signature string          `json:"signature"`
}

// Metadata is all in the protected header: substituting issuer, ID, date,
// schema, algorithm or key ID invalidates the signature just like a data edit.
type Metadata struct {
	Algorithm string    `json:"alg"`
	Type      string    `json:"typ"`
	KeyID     string    `json:"kid"`
	Issuer    string    `json:"iss"`
	ExportID  string    `json:"export_id"`
	Created   time.Time `json:"export_created_at"`
	Schema    int       `json:"export_schema"`
}

type Signer struct{ key ed25519.PrivateKey }

func KeyID(public ed25519.PublicKey) string {
	digest := sha256.Sum256(public)
	return "sha256:" + base64.RawURLEncoding.EncodeToString(digest[:])
}

func LoadPrivate(data []byte) (*Signer, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("expected one PKCS8 private key")
	}
	key, e := x509.ParsePKCS8PrivateKey(block.Bytes)
	if e != nil {
		return nil, errors.New("invalid signing key")
	}
	private, ok := key.(ed25519.PrivateKey)
	if !ok || len(private) != ed25519.PrivateKeySize {
		return nil, errors.New("Ed25519 key required")
	}
	return &Signer{key: private}, nil
}

func LoadPublic(data []byte) (ed25519.PublicKey, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "PUBLIC KEY" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("expected one public key")
	}
	key, e := x509.ParsePKIXPublicKey(block.Bytes)
	if e != nil {
		return nil, errors.New("invalid public key")
	}
	public, ok := key.(ed25519.PublicKey)
	if !ok || len(public) != ed25519.PublicKeySize {
		return nil, errors.New("Ed25519 public key required")
	}
	return public, nil
}

func (s *Signer) PublicPEM() []byte {
	der, _ := x509.MarshalPKIXPublicKey(s.key.Public())
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

func (s *Signer) Sign(issuer, id string, created time.Time, data []byte) (json.RawMessage, error) {
	if issuer == "" || id == "" || created.IsZero() || !json.Valid(data) || len(bytes.TrimSpace(data)) == 0 || bytes.TrimSpace(data)[0] != '{' {
		return nil, errors.New("invalid export snapshot")
	}
	header := Metadata{Algorithm: "Ed25519", Type: "pv-export+json", KeyID: KeyID(s.key.Public().(ed25519.PublicKey)), Issuer: issuer, ExportID: id, Created: created.UTC(), Schema: 1}
	encoded, _ := json.Marshal(header)
	payload, e := normalizedPayload(data)
	if e != nil {
		return nil, e
	}
	p := Package{Protected: base64.RawURLEncoding.EncodeToString(encoded), Payload: payload}
	p.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(s.key, []byte(p.Protected+"."+base64.RawURLEncoding.EncodeToString(p.Payload))))
	out, e := json.Marshal(p)
	if len(out) > MaxPackageBytes {
		return nil, errors.New("export exceeds signed package limit")
	}
	return out, e
}

// strictObject rejects duplicate, unknown and trailing JSON fields. This avoids
// accepting packages for which different readers select different signatures.
func strictObject(data []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	first, e := d.Token()
	if e != nil || first != json.Delim('{') {
		return errors.New("JSON object required")
	}
	seen := map[string]bool{}
	for d.More() {
		key, e := d.Token()
		if e != nil {
			return e
		}
		name, ok := key.(string)
		if !ok || seen[name] {
			return errors.New("duplicate JSON field")
		}
		seen[name] = true
		var value json.RawMessage
		if e = d.Decode(&value); e != nil {
			return e
		}
	}
	if _, e = d.Token(); e != nil {
		return e
	}
	if _, e = d.Token(); e != io.EOF {
		return errors.New("trailing JSON")
	}
	d = json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	return d.Decode(out)
}

// Verify pins the algorithm and supplied trusted key. No URL/key advertised by
// the package is fetched or trusted. New payloads are returned in normalized JSON form; legacy payload bytes are unchanged.
func Verify(data []byte, public ed25519.PublicKey, issuer string) (Metadata, []byte, error) {
	var header Metadata
	var p Package
	bad := errors.New("export signature verification failed")
	if len(data) > MaxPackageBytes || len(public) != ed25519.PublicKeySize || strictObject(data, &p) != nil {
		return header, nil, bad
	}
	encoding := base64.RawURLEncoding.Strict()
	raw, e := encoding.DecodeString(p.Protected)
	if e != nil || len(raw) > 4096 || strictObject(raw, &header) != nil {
		return Metadata{}, nil, bad
	}
	if header.Algorithm != "Ed25519" || (header.Type != "pv-export+jws" && header.Type != "pv-export+json") || header.Schema != 1 || header.KeyID != KeyID(public) || header.Issuer == "" || header.ExportID == "" || header.Created.IsZero() || (issuer != "" && issuer != header.Issuer) {
		return Metadata{}, nil, bad
	}
	// Historical packages encoded the payload as a Base64url JSON string.
	// New packages expose an ordinary JSON object; normalize only JSON whitespace
	// and HTML escaping, preserving numeric literals, field order and values.
	var payload []byte
	var signingPayload string
	if header.Type == "pv-export+jws" {
		if json.Unmarshal(p.Payload, &signingPayload) != nil {
			return Metadata{}, nil, bad
		}
		payload, e = encoding.DecodeString(signingPayload)
	} else {
		payload, e = normalizedPayload(p.Payload)
		signingPayload = base64.RawURLEncoding.EncodeToString(payload)
	}
	if e != nil || !json.Valid(payload) || len(bytes.TrimSpace(payload)) == 0 || bytes.TrimSpace(payload)[0] != '{' {
		return Metadata{}, nil, bad
	}
	signature, e := encoding.DecodeString(p.Signature)
	if e != nil || !ed25519.Verify(public, []byte(p.Protected+"."+signingPayload), signature) {
		return Metadata{}, nil, bad
	}
	return header, payload, nil
}

// normalizedPayload does not deserialize numbers into floating point. Formatting
// the downloaded JSON is safe; reordering fields or rewriting values is not.
func normalizedPayload(data []byte) ([]byte, error) {
	var compact, escaped bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return nil, err
	}
	if compact.Len() == 0 || compact.Bytes()[0] != '{' {
		return nil, errors.New("JSON object required")
	}
	json.HTMLEscape(&escaped, compact.Bytes())
	return escaped.Bytes(), nil
}
