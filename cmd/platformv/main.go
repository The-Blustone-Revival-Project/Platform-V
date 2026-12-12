// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/httpapi"
	"blustone-platformv/internal/storage"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "platformv-accounts")
	key, err := os.ReadFile(os.Getenv("STORAGE_KEY_FILE"))
	if err != nil || len(key) != 32 {
		log.Error("configuration_error", "code", "storage_key")
		os.Exit(1)
	}
	store, err := storage.Open(env("SQLITE_PATH", "/data/accounts.db"), key)
	clear(key)
	if err != nil {
		log.Error("storage_open_failed")
		os.Exit(1)
	}
	defer store.Close()
	var config httpapi.Config
	data, err := os.ReadFile(env("SERVERS_FILE", "config/servers.json"))
	if err == nil {
		err = json.Unmarshal(data, &config)
	}
	if err != nil || config.Validate() != nil {
		log.Error("configuration_error", "code", "servers")
		os.Exit(1)
	}
	otpTTL, err := time.ParseDuration(env("OTP_TTL", "720h"))
	if err != nil || otpTTL < time.Second || otpTTL%time.Second != 0 {
		log.Error("configuration_error", "code", "otp_ttl")
		os.Exit(1)
	}
	h := httpapi.Handler{Service: accounts.Service{Repo: store, OTPTTL: otpTTL}, Config: config, Log: log}
	server := &http.Server{Addr: env("LISTEN_ADDR", ":8090"), Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	cert, keyFile, ca := os.Getenv("TLS_CERT_FILE"), os.Getenv("TLS_KEY_FILE"), os.Getenv("TLS_CLIENT_CA_FILE")
	if cert != "" || keyFile != "" || ca != "" {
		pair, e := tls.LoadX509KeyPair(cert, keyFile)
		pem, readErr := os.ReadFile(ca)
		roots := x509.NewCertPool()
		if e != nil || readErr != nil || !roots.AppendCertsFromPEM(pem) {
			log.Error("configuration_error", "code", "backend_mtls")
			os.Exit(1)
		}
		server.TLSConfig = backendTLS(pair, roots)
	} else if os.Getenv("ALLOW_INSECURE_HTTP") != "true" {
		log.Error("configuration_error", "code", "backend_mtls_required")
		os.Exit(1)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		if server.TLSConfig != nil {
			finished <- server.ListenAndServeTLS("", "")
		} else {
			finished <- server.ListenAndServe()
		}
	}()
	log.Info("service_started", "listen", server.Addr, "mtls", server.TLSConfig != nil)
	select {
	case err = <-finished:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("service_failed")
			os.Exit(1)
		}
	case <-ctx.Done():
		shutdown, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = server.Shutdown(shutdown)
	}
	log.Info("service_stopped")
}

// Backend traffic carries decoded account credentials. Require the same hybrid
// policy as transport; conventional X.509 certificates still authenticate peers.
func backendTLS(pair tls.Certificate, roots *x509.CertPool) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13,
		CurvePreferences: []tls.CurveID{tls.SecP384r1MLKEM1024},
		Certificates:     []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}
}
