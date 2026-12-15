// SPDX-License-Identifier: GPL-3.0-only
// device-reports is an aggregate-only, private-network reader for Grafana and
// other reporting tools. It has no account/collection/key access or write API.
package main

import (
	"blustone-platformv/internal/deviceanalytics"
	"blustone-platformv/internal/observability"
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	log, _ := observability.Logger(os.Stdout, "info")
	path := os.Getenv("DEVICE_REPORTS_FILE")
	if path == "" {
		path = "/device-analytics/reports/reports.db"
	}
	reader, e := deviceanalytics.OpenReporter(path)
	if e != nil {
		log.Error("device_reports_open_failed")
		os.Exit(1)
	}
	defer reader.Close()
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8093"
	}
	server := &http.Server{Addr: addr, Handler: reader, ErrorLog: observability.ServerErrors(log), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	log.Info("device_reports_started")
	select {
	case e = <-done:
		if !errors.Is(e, http.ErrServerClosed) {
			log.Error("device_reports_failed")
			_ = reader.Close()
			os.Exit(1)
		}
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
}
