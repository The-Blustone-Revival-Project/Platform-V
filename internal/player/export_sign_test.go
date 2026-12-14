// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/exportsign"
	"blustone-platformv/internal/registry"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"net/http/httptest"
	"testing"
)

func exportSigner(t *testing.T) (*exportsign.Signer, ed25519.PublicKey) {
	t.Helper()
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	signer, e := exportsign.LoadPrivate(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	if e != nil {
		t.Fatal(e)
	}
	return signer, pub
}
func TestSignedExportLifecycleAndRotation(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	who := link(t, s, "2001")
	worlds, e := s.Servers(ctx)
	if e != nil {
		t.Fatal(e)
	}
	create := func(key string) Request {
		var out Request
		command(t, s, "2001", key, func(st *State, tx *sql.Tx) (any, error) {
			var err error
			out, err = s.DataRequest(ctx, tx, st, "2001", "export", 0, worlds)
			return cleanRequest(out), err
		})
		return out
	}
	unsigned := create("unsigned")
	if len(unsigned.SignedExport) != 0 {
		t.Fatal("unsigned claimed signed")
	}
	signer, public := exportSigner(t)
	s.ExportSigner = signer
	signed := create("signed")
	meta, original, e := exportsign.Verify(signed.SignedExport, public, s.PublicURL)
	if e != nil || !bytes.Equal(original, signed.Export) || meta.ExportID != signed.ID {
		t.Fatal("stored signature mismatch", e)
	}
	newSigner, newPublic := exportSigner(t)
	s.ExportSigner = newSigner
	h := Handler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage"}}}
	fetch := func(actor, id string) *httptest.ResponseRecorder {
		r := trustedRequest("GET", "me/requests/"+id+"/signed-export", "", actor)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	// Retrieve the original package after rotation, never re-sign old snapshots.
	w := fetch("2001", signed.ID)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var response struct {
		Data json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &response)
	if _, _, e = exportsign.Verify(response.Data, public, s.PublicURL); e != nil {
		t.Fatal("old signature lost", e)
	}
	if _, _, e = exportsign.Verify(response.Data, newPublic, s.PublicURL); e == nil {
		t.Fatal("rotation used wrong key")
	}
	if fetch("2002", signed.ID).Code != 404 {
		t.Fatal("cross-account access")
	}
	if fetch("2001", unsigned.ID).Code != 409 {
		t.Fatal("historical unsigned export silently signed")
	}
	newExport := create("new-key")
	if _, _, e = exportsign.Verify(newExport.SignedExport, newPublic, s.PublicURL); e != nil {
		t.Fatal(e)
	}
	pub := Public{Service: s}
	keyReply := httptest.NewRecorder()
	pub.ServeHTTP(keyReply, httptest.NewRequest("GET", "/exports/signing-key", nil))
	if keyReply.Code != 200 || !bytes.Equal(keyReply.Body.Bytes(), newSigner.PublicPEM()) {
		t.Fatal("wrong published public key")
	}
	command(t, s, "2001", "delete-signed", func(st *State, tx *sql.Tx) (any, error) {
		r, e := s.DataRequest(ctx, tx, st, "2001", "deletion", who.PVID, worlds)
		return cleanRequest(r), e
	})
	_ = s.change(ctx, func(st *State, _ *sql.Tx) error {
		for _, r := range st.Requests {
			if r.Kind == "export" && (len(r.Export) != 0 || len(r.SignedExport) != 0) {
				t.Fatal("signed personal data survived deletion")
			}
		}
		return nil
	})
}
