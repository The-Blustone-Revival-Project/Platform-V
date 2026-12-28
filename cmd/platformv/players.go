// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/blobphotos"
	"blustone-platformv/internal/exportsign"
	"blustone-platformv/internal/mailbox"
	"blustone-platformv/internal/player"
	"blustone-platformv/internal/registry"
	"blustone-platformv/internal/storage"
	"crypto/tls"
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
func playerRuntime(log *slog.Logger, store *storage.SQLite, account accounts.Service, app string, reg *registry.Service, management *http.Server) (*player.Service, *http.Server, error) {
	if os.Getenv("PLAYER_FEATURES") != "true" {
		return nil, nil, nil
	}
	bad := errors.New("invalid player feature configuration")
	if reg == nil {
		return nil, nil, bad
	}
	origin := strings.TrimSuffix(os.Getenv("PLAYER_PUBLIC_URL"), "/")
	u, e := url.Parse(origin)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, nil, bad
	}
	contact := os.Getenv("SUPPORT_CONTACT")
	cu, e := url.Parse(contact)
	if e != nil || (cu.Scheme != "mailto" && cu.Scheme != "https") {
		return nil, nil, bad
	}
	if cu.Scheme == "mailto" {
		a, err := mail.ParseAddress(cu.Opaque)
		if err != nil || a.Address != cu.Opaque || cu.RawQuery != "" {
			return nil, nil, bad
		}
	} else if cu.Hostname() == "" || cu.User != nil {
		return nil, nil, bad
	}
	retention, e := time.ParseDuration(env("PLAYER_REQUEST_RETENTION", "720h"))
	if e != nil || retention < time.Hour {
		return nil, nil, bad
	}
	dir := env("PROFILE_DIR", filepath.Join(filepath.Dir(env("SQLITE_PATH", "/data/accounts.db")), "profiles"))
	if e = os.MkdirAll(dir, 0700); e != nil {
		return nil, nil, e
	}
	loginOrigin := strings.TrimSuffix(env("LOGIN_PUBLIC_URL", origin), "/")
	lu, err := url.Parse(loginOrigin)
	if err != nil || lu.Scheme != "https" || lu.Host == "" || lu.Path != "" || lu.RawQuery != "" || lu.Fragment != "" || lu.User != nil {
		return nil, nil, bad
	}
	redirect := env("DISCORD_REDIRECT_URI", loginOrigin+"/oauth/discord/callback")
	if redirect != loginOrigin+"/oauth/discord/callback" {
		return nil, nil, bad
	}
	service := &player.Service{Store: store, Accounts: account, Registry: reg, PublicURL: origin, LoginURL: loginOrigin, SupportContact: contact, PhotoDir: dir, AppCode: app, Retention: retention}
	if err := service.ConfigureWeb(os.Getenv); err != nil {
		return nil, nil, err
	}
	if err := service.ConfigureVisitorWeights(os.Getenv("VILLAGE_VISITOR_WEIGHTS")); err != nil {
		return nil, nil, err
	}
	if path := os.Getenv("SERVICE_MESSAGES_CONFIG_FILE"); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, bad
		}
		config, err := player.ParseMessageSubscriptions(raw, app)
		if err != nil {
			return nil, nil, bad
		}
		service.Messages = config
	}
	if origin := os.Getenv("ACCOUNT_QUEUE_ORIGIN"); origin != "" {
		if service.Messages == nil {
			return nil, nil, bad
		}
		q, err := player.NewPrivacyQueues(origin, os.Getenv("ACCOUNT_QUEUE_CA"), os.Getenv)
		if err != nil {
			return nil, nil, bad
		}
		service.Privacy = q
		if raw := os.Getenv("ACCOUNT_EXPORT_WINDOW"); raw != "" {
			window, err := time.ParseDuration(raw)
			if err != nil || window < time.Second || window > 10*time.Minute {
				return nil, nil, bad
			}
			service.ExportWindow = window
		}
	}
	{
		retention, err := time.ParseDuration(env("SERVICE_MESSAGE_RETENTION", "720h"))
		if err != nil || retention < time.Hour || retention > 365*24*time.Hour || retention%time.Second != 0 {
			return nil, nil, bad
		}
		service.MessageRetention = retention
	}
	if profileOrigin := strings.TrimSuffix(os.Getenv("PROFILE_PUBLIC_URL"), "/"); profileOrigin != "" {
		parsed, err := url.Parse(profileOrigin)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
			return nil, nil, bad
		}
		service.ProfileOrigin = profileOrigin
	}
	if container := os.Getenv("PROFILE_BLOB_CONTAINER_URL"); container != "" {
		if service.ProfileOrigin == "" {
			return nil, nil, bad
		}
		publisher, err := blobphotos.New(container)
		if err != nil {
			return nil, nil, bad
		}
		service.PhotoPublisher = publisher
	}
	for key, target := range map[string]*time.Duration{"NOTIFICATION_TTL": &service.NotificationTTL, "NOTIFICATION_REMINDER_LEAD": &service.NotificationLead} {
		fallback := "5m"
		if key == "NOTIFICATION_REMINDER_LEAD" {
			fallback = "2h"
		}
		value, err := time.ParseDuration(env(key, fallback))
		if err != nil || value < time.Second || value > 24*time.Hour || value%time.Second != 0 {
			return nil, nil, bad
		}
		*target = value
	}
	if err := service.ConfigureRecords(os.Getenv("PLAYER_STATISTICS_WORLDS"), os.Getenv("PLAYER_RESET_HONOR_WORLD")); err != nil {
		return nil, nil, err
	}
	reg.OwnerAvailable = service.OwnerAvailable
	// Workers use the same lifecycle service without browser or issuer credentials.
	if management == nil {
		return service, nil, nil
	}
	secret, e := os.ReadFile(os.Getenv("DISCORD_CLIENT_SECRET_FILE"))
	if e != nil || strings.TrimSpace(string(secret)) == "" || !registry.ValidDiscordID(os.Getenv("DISCORD_CLIENT_ID")) {
		return nil, nil, bad
	}
	defer clear(secret)
	if path := os.Getenv("EXPORT_SIGNING_KEY_FILE"); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, bad
		}
		signer, err := exportsign.LoadPrivate(raw)
		clear(raw)
		if err != nil {
			return nil, nil, bad
		}
		service.ExportSigner = signer
	}
	var identities registry.Identities
	b, e := os.ReadFile(os.Getenv("NATARA_IDENTITIES_FILE"))
	if e != nil || json.Unmarshal(b, &identities) != nil {
		return nil, nil, bad
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect refused") }}
	h, ok := management.Handler.(registry.Handler)
	if !ok {
		return nil, nil, bad
	}
	worlds, err := mailbox.Load(os.Getenv("MAIL_GRANTS_FILE"))
	if err != nil {
		return nil, nil, bad
	}
	days, err := strconv.Atoi(env("MAIL_RETENTION_DAYS", "7"))
	if err != nil || days < 1 || days > 365 {
		return nil, nil, errors.New("MAIL_RETENTION_DAYS must be between 1 and 365")
	}
	service.Mail = &mailbox.Service{RetentionDays: days, Store: store, App: app, Worlds: worlds, Authorize: reg.AuthorizeValidator}
	h.Players = player.Handler{Service: service, Identities: identities, PhotoClient: client, Log: log}
	// A trusted CA and validate scope are necessary, but never activate a game
	// identity on their own. Pin it to the current accepting server owner.
	bindings := player.ValidatorBindings{}
	if path := os.Getenv("GAME_VALIDATOR_IDENTITIES_FILE"); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, bad
		}
		bindings, err = player.ParseValidatorBindings(raw, identities)
		if err != nil {
			return nil, nil, bad
		}
	}
	validator := player.Validator{Service: service, Identities: identities, Bindings: bindings}
	h.Validation = validator
	if origin := os.Getenv("NOTIFICATION_QUEUE_ORIGIN"); origin != "" {
		publisher, err := player.NewNoticePublisher(origin, os.Getenv("NOTIFICATION_QUEUE_CA"), os.Getenv("NOTIFICATION_QUEUE_CERT"), os.Getenv("NOTIFICATION_QUEUE_KEY"))
		if err != nil {
			return nil, nil, err
		}
		service.Publisher = publisher
	}
	if err := service.ConfigurePVSupport(os.Getenv("PV_SUPPORT_DISCORD_IDS")); err != nil {
		return nil, nil, err
	}
	if origin := os.Getenv("BROADCAST_QUEUE_ORIGIN"); origin != "" {
		publisher, err := player.NewNoticePublisher(origin, os.Getenv("BROADCAST_QUEUE_CA"), os.Getenv("BROADCAST_QUEUE_CERT"), os.Getenv("BROADCAST_QUEUE_KEY"))
		if err != nil {
			return nil, nil, err
		}
		publisher.SetBroadcastEndpoint()
		service.BroadcastPublisher = publisher
	}
	previousVerify := management.TLSConfig.VerifyConnection
	management.TLSConfig.VerifyConnection = func(state tls.ConnectionState) error {
		if previousVerify != nil {
			if err := previousVerify(state); err != nil {
				return err
			}
		}
		return validator.VerifyConnection(state)
	}
	h.Notifications = player.NotificationHandler{Service: service, Identities: identities, Log: log}
	h.ServiceMessages = player.ServiceMessageHandler{Service: service, Log: log}
	h.ServiceMessageAdmin = player.ServiceMessageAdminHandler{Service: service, Identities: identities}
	management.Handler = h
	if chat, err := service.ConfigureChat(os.Getenv); err != nil {
		return nil, nil, err
	} else if chat != nil {
		mux := http.NewServeMux()
		mux.Handle("/internal/accounts/v1/resolve-chat-context", chat)
		mux.Handle("/internal/accounts/v1/chat-statistics", chat)
		mux.Handle("/", h)
		management.Handler = mux
	}
	public := &http.Server{Addr: env("PUBLIC_LISTEN_ADDR", ":8092"), Handler: player.Public{Log: log, Service: service, Discord: player.DiscordClient{ID: os.Getenv("DISCORD_CLIENT_ID"), Secret: strings.TrimSpace(string(secret)), Redirect: redirect, Client: client}, PhotoClient: client}, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	return service, public, nil
}
