// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/player"
	"blustone-platformv/internal/registry"
	"blustone-platformv/internal/storage"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Optional public web/image listener is intended for infrastructure TLS
// termination. It never exposes Natara or the logical credential backend.
func playerRuntime(log *slog.Logger, store *storage.SQLite, account accounts.Service, app string, reg *registry.Service, management *http.Server) (*player.Service, *http.Server, player.Mailer, int, error) {
	if os.Getenv("PLAYER_FEATURES") != "true" {
		return nil, nil, nil, 0, nil
	}
	bad := errors.New("invalid player feature configuration")
	if reg == nil || management == nil {
		return nil, nil, nil, 0, bad
	}
	origin := strings.TrimSuffix(os.Getenv("PLAYER_PUBLIC_URL"), "/")
	u, e := url.Parse(origin)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, nil, nil, 0, bad
	}
	contact := os.Getenv("SUPPORT_CONTACT")
	cu, e := url.Parse(contact)
	if e != nil || (cu.Scheme != "mailto" && cu.Scheme != "https") {
		return nil, nil, nil, 0, bad
	}
	if cu.Scheme == "mailto" {
		a, err := mail.ParseAddress(cu.Opaque)
		if err != nil || a.Address != cu.Opaque || cu.RawQuery != "" {
			return nil, nil, nil, 0, bad
		}
	} else if cu.Hostname() == "" || cu.User != nil {
		return nil, nil, nil, 0, bad
	}
	retention, e := time.ParseDuration(env("PLAYER_REQUEST_RETENTION", "720h"))
	if e != nil || retention < time.Hour {
		return nil, nil, nil, 0, bad
	}
	dir := env("PROFILE_DIR", filepath.Join(filepath.Dir(env("SQLITE_PATH", "/data/accounts.db")), "profiles"))
	if e = os.MkdirAll(dir, 0700); e != nil {
		return nil, nil, nil, 0, e
	}
	secret, e := os.ReadFile(os.Getenv("DISCORD_CLIENT_SECRET_FILE"))
	if e != nil || strings.TrimSpace(string(secret)) == "" || !registry.ValidDiscordID(os.Getenv("DISCORD_CLIENT_ID")) {
		return nil, nil, nil, 0, bad
	}
	redirect := env("DISCORD_REDIRECT_URI", origin+"/oauth/discord/callback")
	if redirect != origin+"/oauth/discord/callback" {
		return nil, nil, nil, 0, bad
	}
	service := &player.Service{Store: store, Accounts: account, Registry: reg, PublicURL: origin, SupportContact: contact, PhotoDir: dir, AppCode: app, Retention: retention}
	for key, target := range map[string]*time.Duration{"NOTIFICATION_TTL": &service.NotificationTTL, "NOTIFICATION_LEASE": &service.NotificationLease, "NOTIFICATION_REMINDER_LEAD": &service.NotificationLead} {
		fallback := "5m"
		if key == "NOTIFICATION_LEASE" {
			fallback = "30s"
		}
		if key == "NOTIFICATION_REMINDER_LEAD" {
			fallback = "2h"
		}
		value, err := time.ParseDuration(env(key, fallback))
		if err != nil || value < time.Second || value > 24*time.Hour || value%time.Second != 0 {
			return nil, nil, nil, 0, bad
		}
		*target = value
	}
	reg.OwnerAvailable = service.OwnerAvailable
	var identities registry.Identities
	b, e := os.ReadFile(os.Getenv("NATARA_IDENTITIES_FILE"))
	if e != nil || json.Unmarshal(b, &identities) != nil {
		return nil, nil, nil, 0, bad
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect refused") }}
	h, ok := management.Handler.(registry.Handler)
	if !ok {
		return nil, nil, nil, 0, bad
	}
	h.Players = player.Handler{Service: service, Identities: identities, PhotoClient: client, Log: log}
	h.Validation = player.Validator{Service: service, Identities: identities}
	h.Notifications = player.NotificationHandler{Service: service, Identities: identities, Log: log}
	management.Handler = h
	public := &http.Server{Addr: env("PUBLIC_LISTEN_ADDR", ":8092"), Handler: player.Public{Service: service, Discord: player.DiscordClient{ID: os.Getenv("DISCORD_CLIENT_ID"), Secret: strings.TrimSpace(string(secret)), Redirect: redirect, Client: client}, PhotoClient: client}, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	clear(secret)
	var mailer player.Mailer
	attempts, e := strconv.Atoi(env("SMTP_MAX_ATTEMPTS", "8"))
	if e != nil || attempts < 1 || attempts > 20 {
		return nil, nil, nil, 0, bad
	}
	if os.Getenv("SMTP_HOST") != "" {
		password := ""
		if file := os.Getenv("SMTP_PASSWORD_FILE"); file != "" {
			raw, e := os.ReadFile(file)
			if e != nil {
				return nil, nil, nil, 0, bad
			}
			password = strings.TrimRight(string(raw), "\r\n")
			clear(raw)
		}
		smtp := player.SMTP{Host: os.Getenv("SMTP_HOST"), Port: env("SMTP_PORT", "587"), Mode: env("SMTP_TLS_MODE", "starttls"), Username: os.Getenv("SMTP_USERNAME"), Password: password, From: os.Getenv("SMTP_FROM"), ReplyTo: os.Getenv("SMTP_REPLY_TO"), NoAuth: os.Getenv("SMTP_NO_AUTH") == "true"}
		if smtp.Validate() != nil {
			return nil, nil, nil, 0, bad
		}
		mailer = smtp
	} else {
		log.Info("mail_disabled", "external_requests_remain_pending", true)
	}
	return service, public, mailer, attempts, nil
}
