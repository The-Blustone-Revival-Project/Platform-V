// SPDX-License-Identifier: GPL-3.0-only
package mailbox

import (
	"blustone-platformv/pkg/mailgrant"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestMutualTLSWorldGrant(t *testing.T) {
	s, u, _ := setup(t)
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "world.db"))
	must(t, err)
	defer db.Close()
	must(t, mailgrant.Install(t.Context(), db))
	_, err = db.Exec("CREATE TABLE inventory(n INTEGER); INSERT INTO inventory VALUES(0)")
	must(t, err)
	var fail, lose atomic.Bool
	fail.Store(true)
	lose.Store(true)
	const identity = "spiffe://test/pv-mail"
	world := mailgrant.Receiver{World: 4, PVIdentity: identity, DB: db, Credit: func(ctx context.Context, tx *sql.Tx, id uint32, items []Item) error {
		if id != u.Account.PVID || len(items) != 1 || items[0].Code != "fuel" {
			return Invalid
		}
		_, e := tx.ExecContext(ctx, "UPDATE inventory SET n=n+?", items[0].Quantity)
		if fail.Swap(false) {
			return errors.New("rollback")
		}
		return e
	}}
	// Use one disposable test-only identity with both EKUs.
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	must(t, err)
	uri, _ := url.Parse(identity)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, URIs: []*url.URL{uri}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	must(t, err)
	cert, err := x509.ParseCertificate(der)
	must(t, err)
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/summary" {
			var in struct {
				ID         uint32   `json:"pvid"`
				Candidates []uint32 `json:"candidate_ids"`
			}
			if json.NewDecoder(r.Body).Decode(&in) != nil {
				w.WriteHeader(400)
				return
			}
			if len(in.Candidates) > 0 {
				json.NewEncoder(w).Encode(object{"world_id": 4, "eligible_ids": in.Candidates})
				return
			}
			json.NewEncoder(w).Encode(object{"pvid": u.Account.PVID, "world_id": 4, "exists": true, "free_manda": 83, "area10": true})
			return
		}
		rec := httptest.NewRecorder()
		world.ServeHTTP(rec, r)
		if rec.Code == 200 && lose.Swap(false) {
			w.WriteHeader(502)
			return
		}
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.SecP384r1MLKEM1024}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	server.StartTLS()
	defer server.Close()
	file := func(name string, b []byte) string {
		path := filepath.Join(t.TempDir(), name)
		must(t, os.WriteFile(path, b, 0600))
		return path
	}
	crt := file("cert", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	raw, err := x509.MarshalECPrivateKey(key)
	must(t, err)
	k := file("key", pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: raw}))
	cfg, err := json.Marshal(object{"worlds": []object{{"world_id": 4, "owner_discord_id": "1234", "url": server.URL, "summary_url": server.URL + "/summary", "cert_file": crt, "ca_file": crt, "key_file": k}}})
	must(t, err)
	s.Worlds, err = Load(file("cfg", cfg))
	must(t, err)
	selected, err := s.Visitors(t.Context(), 4, []uint32{u.Account.PVID})
	must(t, err)
	if len(selected) != 1 || selected[0] != u.Account.PVID {
		t.Fatal(selected)
	}
	balance, err := s.Summary(t.Context(), 4, u.Account.PVID)
	must(t, err)
	if !balance.Exists || balance.Free != 83 || !balance.Area10 {
		t.Fatal(balance)
	}
	if _, err = s.Summary(t.Context(), 4, u.Account.PVID+1); !errors.Is(err, Unavailable) {
		t.Fatal("accepted another player balance")
	}
	must(t, s.seedLegacyMail(t.Context(), 4, "1234", Publish{PVID: u.Account.PVID, Event: "one", Content: "reward", Attachment: &Attachment{"Fuel", []Item{{Code: "fuel", Quantity: 7}}}}))
	for i, want := range []int{0, 7, 7, 7} {
		_, err = s.Native(t.Context(), u.Account.PVID, u.OTP, "TakeAttachment", url.Values{"message_id": {"1"}})
		if (i < 2) != errors.Is(err, Unavailable) || i >= 2 && err != nil {
			t.Fatalf("attempt %d: %v", i, err)
		}
		var got int
		must(t, db.QueryRow("SELECT n FROM inventory").Scan(&got))
		if got != want {
			t.Fatalf("inventory %d want %d", got, want)
		}
	}
}
