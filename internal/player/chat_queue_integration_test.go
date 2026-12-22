// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/registry"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// Opt-in cross-repository integration. Uses real private HTTP handlers, TLS 1.3
// hybrid negotiation, the compiled Go bridge and Chat's real erasure worker. All
// accounts, certificates, databases and transcript files are disposable fixtures.
func TestChatQueueEndToEnd(t *testing.T) {
	chat := os.Getenv("BLUSTONE_CHAT_E2E_PATH")
	if chat == "" {
		t.Skip("set BLUSTONE_CHAT_E2E_PATH and BLUSTONE_CHAT_E2E_PYTHON for local cross-project test")
	}
	python := os.Getenv("BLUSTONE_CHAT_E2E_PYTHON")
	if python == "" {
		t.Fatal("BLUSTONE_CHAT_E2E_PYTHON required")
	}
	repo, e := filepath.Abs("../..")
	if e != nil {
		t.Fatal(e)
	}
	temp := t.TempDir()
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	bridge := filepath.Join(temp, "natara-client"+suffix)
	build := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"+suffix), "build", "-o", bridge, "./cmd/natara-client")
	build.Dir = repo
	if b, e := build.CombinedOutput(); e != nil {
		t.Fatalf("build bridge: %v %s", e, b)
	}
	serverCert, chatCert, gameCert, roots, caPath, chatCertPath, chatKeyPath := queueTestPKI(t, temp)
	s := fixture(t)
	enableMessages(t, s)
	s.Now = func() time.Time { return time.Now().UTC() }
	s.Accounts.Now = s.Now
	s.MessageLease = 5 * time.Second
	const subject = "123450987654321012"
	v := link(t, s, subject)
	ctx := context.Background()
	if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		_, e := tx.Exec("INSERT INTO account_visits(pvid,server_id,first_at,last_at) VALUES(?,?,?,?)", v.PVID, 4, s.now().Unix(), s.now().Unix())
		return e
	}); e != nil {
		t.Fatal(e)
	}
	ids := registry.Identities{"spiffe://test/chat": {"manage"}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := registry.Handler{Service: s.Registry, Identities: ids, Log: log, Players: Handler{Service: s, Identities: ids, Log: log}, ServiceMessages: ServiceMessageHandler{Service: s, Log: log}}
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.SecP384r1MLKEM1024}, Certificates: []tls.Certificate{serverCert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}
	server.StartTLS()
	defer server.Close()
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.SecP384r1MLKEM1024}, RootCAs: roots, Certificates: []tls.Certificate{chatCert}}}}
	defer client.CloseIdleConnections()
	call := func(client *http.Client, method, path, body string) []byte {
		t.Helper()
		r, e := http.NewRequest(method, server.URL+path, bytes.NewBufferString(body))
		if e != nil {
			t.Fatal(e)
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Discord-User-ID", subject)
		r.Header.Set("Idempotency-Key", "synthetic_e2e_deletion")
		response, e := client.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer response.Body.Close()
		data, e := io.ReadAll(response.Body)
		if e != nil {
			t.Fatal(e)
		}
		if response.StatusCode != 200 {
			t.Fatalf("%s: status %d %s", path, response.StatusCode, data)
		}
		if response.TLS == nil || response.TLS.Version != tls.VersionTLS13 {
			t.Fatal("TLS 1.3 was not negotiated")
		}
		return data
	}
	body := `{"kind":"deletion","confirm_pvid":` + strconv.FormatUint(uint64(v.PVID), 10) + `}`
	response := call(client, "POST", "/internal/natara/v1/players/me/requests", body)
	var envelope struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if e = json.Unmarshal(response, &envelope); e != nil || envelope.Data.ID == "" {
		t.Fatalf("deletion result: %s %v", response, e)
	}
	var cutoff time.Time
	if e = s.change(ctx, func(st *State, _ *sql.Tx) error { cutoff = st.Requests[envelope.Data.ID].CreatedAt; return nil }); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Store.Lookup(ctx, v.PVID); e == nil {
		t.Fatal("account not erased")
	}
	run := func(mode string) {
		t.Helper()
		cmd := exec.Command(python, filepath.Join(repo, "tools", "test_chat_queue_worker.py"), "--chat-root", chat, "--state", filepath.Join(temp, "chat-state"), "--mode", mode, "--bridge", bridge, "--origin", server.URL, "--ca", caPath, "--cert", chatCertPath, "--key", chatKeyPath, "--cutoff", cutoff.Format(time.RFC3339Nano))
		cmd.Dir = temp
		// Do not inherit credentials or runtime endpoints. Only interpreter/tool basics
		// are needed; imports resolve exclusively through the explicit source directory.
		for _, name := range []string{"SystemRoot", "WINDIR", "PATH", "TEMP", "TMP", "USERPROFILE", "HOME", "VIRTUAL_ENV"} {
			if value := os.Getenv(name); value != "" {
				cmd.Env = append(cmd.Env, name+"="+value)
			}
		}
		cmd.Env = append(cmd.Env, "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1")
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("Chat %s: %v %s", mode, e, output)
		}
		t.Logf("Chat %s: %s", mode, bytes.TrimSpace(output))
	}
	run("seed")
	run("crash")
	run("verify-partial")
	// Inspect only synthetic queue state, checking the strict Chat projection.
	var leased serviceMessage
	if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		return s.messageTx(ctx, tx, func(q *messageState) error {
			for _, m := range q.Events {
				if m.Kind == chatErasure {
					leased = m
				}
			}
			return nil
		})
	}); e != nil {
		t.Fatal(e)
	}
	if leased.Status != "leased" {
		t.Fatalf("interrupted job was incorrectly acknowledged: %s", leased.Status)
	}
	select {
	case <-time.After(time.Until(leased.LeaseUntil) + 100*time.Millisecond):
	case <-time.After(8 * time.Second):
		t.Fatal("unexpected lease duration")
	}
	run("run")
	run("verify")
	// Completion is observed over the same request-status API Natara will use.
	data := call(client, "GET", "/internal/natara/v1/players/me/requests/"+envelope.Data.ID, "")
	var status struct {
		Data struct {
			Services []ServiceProgress `json:"service_messages"`
		} `json:"data"`
	}
	if e = json.Unmarshal(data, &status); e != nil {
		t.Fatal(e)
	}
	completed := false
	for _, p := range status.Data.Services {
		if p.Audience == "chat" && p.Status == "completed" {
			completed = true
		}
	}
	if !completed {
		t.Fatalf("PV did not record Chat completion: %s", data)
	}
	// A second worker invocation is idle; a completed job is not redelivered.
	run("run")
	run("verify")
	gameClient := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.SecP384r1MLKEM1024}, RootCAs: roots, Certificates: []tls.Certificate{gameCert}}}}
	defer gameClient.CloseIdleConnections()
	gameResponse := call(gameClient, "POST", "/internal/services/v1/messages/claim", `{"limit":1}`)
	var game struct {
		Data []ServiceMessageDelivery `json:"data"`
	}
	if e = json.Unmarshal(gameResponse, &game); e != nil || len(game.Data) != 1 {
		t.Fatal("game delivery missing", e)
	}
	if game.Data[0].Kind != gameErasure || len(game.Data[0].Payload) != 1 || game.Data[0].Payload["pvid"] != strconv.FormatUint(uint64(v.PVID), 10) || bytes.Contains(gameResponse, []byte(subject)) || bytes.Contains(gameResponse, []byte("discord_user_id")) {
		t.Fatal("game audience isolation failed")
	}
	if game.Data[0].ID == leased.ID {
		t.Fatal("shared cross-audience delivery ID")
	}
	t.Log("PASS: real mTLS bridge, partial cleanup/restart/redelivery, cutoff and other-user preservation, PV completion, and game/Chat identity separation; no production/provider access")
}

func queueTestPKI(t *testing.T, dir string) (server, chat, game tls.Certificate, roots *x509.CertPool, caPath, chatPath, chatKeyPath string) {
	t.Helper()
	now := time.Now()
	rootKey, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	root := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Synthetic queue test CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	der, e := x509.CreateCertificate(rand.Reader, root, root, &rootKey.PublicKey, rootKey)
	if e != nil {
		t.Fatal(e)
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	roots = x509.NewCertPool()
	roots.AppendCertsFromPEM(ca)
	caPath = filepath.Join(dir, "ca.pem")
	if e = os.WriteFile(caPath, ca, 0600); e != nil {
		t.Fatal(e)
	}
	issue := func(name string, serial int64, isServer bool) (tls.Certificate, string, string) {
		key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			t.Fatal(e)
		}
		leaf := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "Synthetic " + name}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
		if isServer {
			leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
			leaf.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
		} else {
			leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
			uri, _ := url.Parse("spiffe://test/" + name)
			leaf.URIs = []*url.URL{uri}
		}
		cert, e := x509.CreateCertificate(rand.Reader, leaf, root, &key.PublicKey, rootKey)
		if e != nil {
			t.Fatal(e)
		}
		keyDER, e := x509.MarshalPKCS8PrivateKey(key)
		if e != nil {
			t.Fatal(e)
		}
		certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})
		keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
		pair, e := tls.X509KeyPair(certPEM, keyPEM)
		if e != nil {
			t.Fatal(e)
		}
		certFile, keyFile := filepath.Join(dir, name+".pem"), filepath.Join(dir, name+".key")
		if e = os.WriteFile(certFile, certPEM, 0600); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(keyFile, keyPEM, 0600); e != nil {
			t.Fatal(e)
		}
		return pair, certFile, keyFile
	}
	server, _, _ = issue("server", 2, true)
	chat, chatPath, chatKeyPath = issue("chat", 3, false)
	game, _, _ = issue("game", 4, false)
	return
}
