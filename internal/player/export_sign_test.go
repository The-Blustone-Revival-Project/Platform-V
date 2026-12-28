// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"archive/zip"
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
	"io"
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
		if err := s.change(ctx, func(st *State, _ *sql.Tx) error {
			out = st.Requests[out.ID]
			if err := s.finalizeExport(st, &out); err != nil {
				return err
			}
			st.Requests[out.ID] = out
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	// Simulate a snapshot persisted by an older unsigned deployment.
	unsigned := Request{ID: "legacy-unsigned", Owner: "2001", PVID: who.PVID, Kind: "export", Export: json.RawMessage(`{"pvid":123}`)}
	if e = s.change(ctx, func(st *State, _ *sql.Tx) error { st.Requests[unsigned.ID] = unsigned; return nil }); e != nil {
		t.Fatal(e)
	}
	signer, public := exportSigner(t)
	s.ExportSigner = signer
	signed := create("signed")
	meta, original, e := verifyDelivery(signed.SignedExport, public, s.PublicURL)
	if e != nil || !bytes.Contains(original, []byte("Platform/Account.json")) || meta.ExportID != signed.ID {
		t.Fatal("stored signature mismatch", e)
	}
	newSigner, newPublic := exportSigner(t)
	s.ExportSigner = newSigner
	h := Handler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage"}}}
	fetch := func(actor, id string) *httptest.ResponseRecorder {
		r := trustedRequest("GET", "me/requests/"+id+"/export", "", actor)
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
	if _, _, e = verifyDelivery(response.Data, public, s.PublicURL); e != nil {
		t.Fatal("old signature lost", e)
	}
	if _, _, e = verifyDelivery(response.Data, newPublic, s.PublicURL); e == nil {
		t.Fatal("rotation used wrong key")
	}
	if fetch("2002", signed.ID).Code != 404 {
		t.Fatal("cross-account access")
	}
	if fetch("2001", unsigned.ID).Code != 409 {
		t.Fatal("historical unsigned export silently signed")
	}
	removed := httptest.NewRecorder()
	h.ServeHTTP(removed, trustedRequest("GET", "me/requests/"+signed.ID+"/signed-export", "", "2001"))
	if removed.Code != 404 {
		t.Fatal("retired signed-export route still exposed", removed.Code)
	}
	newExport := create("new-key")
	if _, _, e = verifyDelivery(newExport.SignedExport, newPublic, s.PublicURL); e != nil {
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

func TestExportRequiresSigningWithoutPersistingUnsignedRequest(t *testing.T) {
	s := fixture(t)
	link(t, s, "2001")
	s.ExportSigner = nil
	worlds, err := s.Servers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	err = s.change(context.Background(), func(st *State, tx *sql.Tx) error {
		_, err := s.DataRequest(context.Background(), tx, st, "2001", "export", 0, worlds)
		return err
	})
	if err == nil || err.Error() != "export_signing_unavailable" {
		t.Fatal("unsigned export created", err)
	}
	_ = s.change(context.Background(), func(st *State, _ *sql.Tx) error {
		for _, r := range st.Requests {
			if r.Kind == "export" {
				t.Fatal("unsigned request persisted")
			}
		}
		return nil
	})
	h := Handler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage"}}}
	request := trustedRequest("POST", "me/requests", `{"kind":"export"}`, "2001")
	request.Header.Set("Idempotency-Key", "missing_signer")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, request)
	if w.Code != 503 {
		t.Fatal("missing signing key must fail closed", w.Code, w.Body.String())
	}
}

func archiveBytes(delivery []byte) []byte {
	var v exportsign.ArchiveEnvelope
	if json.Unmarshal(delivery, &v) == nil && v.Format == exportsign.ArchiveFormat {
		return v.Archive
	}
	return delivery
}
func verifyDelivery(delivery []byte, key ed25519.PublicKey, issuer string) (exportsign.Manifest, []byte, error) {
	return exportsign.VerifyArchive(archiveBytes(delivery), key, issuer)
}
func member(t *testing.T, delivery []byte, name string) []byte {
	t.Helper()
	b := archiveBytes(delivery)
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	r, err := z.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
