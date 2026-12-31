// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/discovery"
	"blustone-platformv/internal/httpapi"
	"blustone-platformv/internal/nicknames"
	"blustone-platformv/internal/observability"
	"blustone-platformv/internal/pushoptions"
	"blustone-platformv/internal/region"
	"blustone-platformv/internal/registry"
	"blustone-platformv/internal/storage"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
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
	mode, ok := parseMode(os.Args[1:])
	if !ok {
		fmt.Fprintln(os.Stderr, "usage: platformv [serve [--with-workers] | worker]")
		os.Exit(2)
	}
	concurrency, err := workerConcurrency()
	if err != nil {
		fmt.Fprintln(os.Stderr, "PLAYER_WORKER_CONCURRENCY must be 1 through 3")
		os.Exit(2)
	}
	log, logErr := observability.Logger(os.Stdout, env("LOG_LEVEL", "info"))
	if logErr != nil {
		fmt.Fprintln(os.Stderr, "invalid LOG_LEVEL")
		os.Exit(1)
	}
	summaryInterval, logErr := observability.SummaryInterval(env("LOG_SUMMARY_INTERVAL", "60s"))
	if logErr != nil {
		log.Error("configuration_error", "code", "log_summary_interval")
		os.Exit(1)
	}
	tracker := observability.New(log)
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
	validateConfig := config.Validate
	if os.Getenv("NATARA_LISTEN_ADDR") != "" {
		validateConfig = config.ValidateRegistry
	}
	if err != nil || validateConfig() != nil {
		log.Error("configuration_error", "code", "servers")
		os.Exit(1)
	}
	otpTTL, err := time.ParseDuration(env("OTP_TTL", "720h"))
	if err != nil || otpTTL < time.Second || otpTTL%time.Second != 0 {
		log.Error("configuration_error", "code", "otp_ttl")
		os.Exit(1)
	}
	config.DefaultProfileURL, err = defaultProfileURL()
	if err != nil {
		log.Error("configuration_error", "code", "default_profile_url")
		os.Exit(1)
	}
	if v := os.Getenv("PLATFORM_MANDA_ENABLED"); v != "" && v != "false" && v != "true" {
		log.Error("configuration_error", "code", "platform_manda_enabled")
		os.Exit(1)
	}
	scope := env("LOGIN_EXCLUSIVITY", "game")
	if scope != "game" && scope != "platform" {
		log.Error("configuration_error", "code", "login_exclusivity")
		os.Exit(1)
	}
	h := httpapi.Handler{Service: accounts.Service{DefaultApp: config.AppCode, GameApps: config.GameApps, PlatformExclusive: scope == "platform", Repo: store, OTPTTL: otpTTL}, Config: config, Log: log}
	if path := os.Getenv("GEOLITE_CITY_FILE"); mode.api && path != "" {
		g := region.OpenGeo(path, log)
		defer g.Close()
		h.EstimateZone = g.Estimate
	}
	var reserved []string
	if path := os.Getenv("NICKNAME_RESERVED_FILE"); path != "" {
		raw, e := os.ReadFile(path)
		if e != nil || json.Unmarshal(raw, &reserved) != nil {
			log.Error("configuration_error", "code", "nickname_reserved")
			os.Exit(1)
		}
	}
	h.Nicknames = nicknames.Default(reserved)
	h.Nicknames.ExtraReservedCharacters = os.Getenv("NICKNAME_RESERVED_CHARACTERS")
	h.ConfirmName = store.ConfirmNickname
	h.NameConfirmed = store.NicknameConfirmed
	h.GameOptions = func(ctx context.Context, id uint32, otp string, patch []pushoptions.Option, writing bool) ([]pushoptions.Option, error) {
		return pushoptions.Native(ctx, store, accounts.SelectedApp(ctx), id, otp, patch, writing, time.Now().UTC())
	}

	// Device submissions use an in-process channel owned by the API.
	deviceAnalytics, err := deviceAnalyticsRuntimeForMode(mode)
	if err != nil {
		log.Error("configuration_error", "code", "device_analytics")
		os.Exit(1)
	}
	if deviceAnalytics != nil {
		defer deviceAnalytics.Close()
		if os.Getenv("DEVICE_ANALYTICS_ENABLED") == "true" {
			h.DeviceObservation = deviceAnalytics.Enqueue
		}
	}
	if path := os.Getenv("DISCOVERY_FILE"); path != "" {
		h.PVSupportURL = func(context.Context) (string, error) {
			cfg, err := discovery.Load(path)
			if err != nil {
				return "", err
			}
			for _, entry := range cfg.URLs {
				if entry.Key == "customer_service" {
					if entry.Parameters != "" {
						return "", errors.New("customer_service must not require native parameter formatting")
					}
					return entry.Address, nil
				}
			}
			return "", nil
		}
	}
	server := &http.Server{Addr: env("LISTEN_ADDR", ":8090"), Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	cert, keyFile, ca := os.Getenv("TLS_CERT_FILE"), os.Getenv("TLS_KEY_FILE"), os.Getenv("TLS_CLIENT_CA_FILE")
	if mode.api {
		if cert != "" || keyFile != "" || ca != "" {
			pair, e := tls.LoadX509KeyPair(cert, keyFile)
			pem, readErr := os.ReadFile(ca)
			roots := x509.NewCertPool()
			if e != nil || readErr != nil || !roots.AppendCertsFromPEM(pem) {
				log.Error("configuration_error", "code", "backend_mtls")
				os.Exit(1)
			}
			server.TLSConfig = backendTLS(pair, roots)
		} else {
			log.Error("configuration_error", "code", "backend_mtls_required")
			os.Exit(1)
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var analyticsDone chan struct{}
	if deviceAnalytics != nil {
		analyticsDone = make(chan struct{})
		go func() { defer close(analyticsDone); deviceAnalytics.Run(ctx, log) }()
	}
	reg, management, closeRegistry, err := registryRuntime(log, mode.api)
	if err != nil {
		log.Error("configuration_error", "code", "natara_registry")
		os.Exit(1)
	}
	defer closeRegistry()
	servers := []*http.Server{server}
	var healthDone chan struct{}
	if reg != nil {
		h.ServerLookup = func(ctx context.Context, id int32) (httpapi.Server, bool, error) {
			v, ok, e := reg.Resolve(ctx, id)
			return httpapi.Server{ID: v.ID, PublicURL: v.PublicURL, ResourceVersion: v.ResourceVersion, ResourceDownloadURL: v.ResourceDownloadURL, WebLinks: v.WebLinks, ChatURLs: v.ChatURLs}, ok, e
		}
		server.Handler = h
		servers = append(servers, management)
		if mode.workers {
			healthDone = make(chan struct{})
			go func() { defer close(healthDone); reg.RunHealth(ctx, log) }()
		}
		if mode.api {
			log.Info("natara_service_started", "listen", management.Addr)
		}
	}
	players, public, err := playerRuntime(log, store, h.Service, config.AppCode, reg, management)
	if err != nil {
		log.Error("configuration_error", "code", "player_features")
		os.Exit(1)
	}
	var playerDone chan struct{}
	if players != nil && mode.api {
		if err := players.DisablePendingWorlds(ctx); err != nil {
			log.Error("configuration_error", "code", "pending_owner_worlds")
			os.Exit(1)
		}
		players.PlatformMandaEnabled = os.Getenv("PLATFORM_MANDA_ENABLED") == "true"
		h.Mail = players.Mail
		h.ColdWorld = players.ColdWorld
		h.LoginDenied = players.NotifyEntryDenied
		h.ProfileURL = players.ProfileURL
		players.Nicknames = h.Nicknames
		h.WebOrigin = players.PublicURL
		h.SNSList = players.SNSList
		server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/relation/") || r.URL.Path == "/v2/purchase/ReqIAPRef" {
				players.Relations(w, r)
			} else if r.URL.Path == "/pv_account/get_token" {
				if players.Web.Enabled {
					ctx, e := httpapi.WebLaunchContext(r, config.TransportIdentities)
					if e != nil {
						w.WriteHeader(403)
						return
					}
					r = r.WithContext(ctx)
				}
				players.TokenHandler(w, r)
			} else if players.Web.Enabled && (r.URL.Path == "/web/account" || r.URL.Path == "/web/fight-club" || strings.HasPrefix(r.URL.Path, "/web-api/")) {
				if !httpapi.TransportIdentity(r, config.TransportIdentities) {
					w.WriteHeader(403)
					return
				}
				players.ForwardWeb(public.Handler, w, r)
			} else if r.URL.Path == "/account/Unregister" {
				players.UnregisterHandler(w, r)
			} else {
				h.ServeHTTP(w, r)
			}
		})
		servers = append(servers, public)
	}
	if players != nil && mode.workers {
		playerDone = make(chan struct{})
		go func() {
			defer close(playerDone)
			if players.Mail != nil && len(players.Mail.Worlds) > 0 {
				recovery, stop := context.WithTimeout(ctx, 15*time.Second)
				n, err := players.Mail.RecoverOpened(recovery, 100)
				stop()
				if err != nil || n > 0 {
					log.Info("mail_opened_recovery", "completed", n, "incomplete", err != nil)
				}
			}
			players.RunWorkers(ctx, log, concurrency)
		}()
	}

	log.Info("execution_mode", "api", mode.api, "workers", mode.workers, "player_concurrency", concurrency)
	if !mode.api {
		if reg == nil {
			log.Error("worker_requires_registry")
			os.Exit(1)
		}
		<-ctx.Done()
		<-healthDone
		if playerDone != nil {
			<-playerDone
		}
		log.Info("workers_stopped")
		return
	}
	if path := os.Getenv("DISCOVERY_FILE"); path != "" {
		if _, e := discovery.Load(path); e != nil {
			log.Error("configuration_error", "code", "discovery")
			os.Exit(1)
		}
		dh := discovery.Handler{AppCode: config.AppCode, Games: h.Service, Log: log, Config: func() (discovery.Config, error) { return discovery.Load(path) }}
		dh.Catalog = func(ctx context.Context, lang string) (registry.Catalog, error) {
			if reg != nil {
				c, _, e := reg.Catalog(ctx, lang)
				return c, e
			}
			c := registry.Catalog{Rows: []registry.CatalogRow{}, Names: []registry.CatalogName{}, Options: []registry.Option{}}
			for _, v := range config.Servers {
				name := v.Name
				if name == "" {
					name = fmt.Sprintf("Server %d", v.ID)
				}
				c.Rows = append(c.Rows, registry.CatalogRow{ID: v.ID, State: 1})
				c.Names = append(c.Names, registry.CatalogName{ID: v.ID, Lang: lang, Name: name, Description: v.Description})
			}
			if len(config.Servers) > 0 {
				id := config.Servers[0].ID
				c.Recommended = &id
				c.Options = append(c.Options, registry.Option{Key: "recommend_server", Value: id})
			}
			return c, nil
		}
		backend := server.Handler
		server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/launcher/GetBaseInfo" {
				dh.ServeHTTP(w, r)
			} else {
				backend.ServeHTTP(w, r)
			}
		})
		log.Info("discovery_enabled")
	}
	go tracker.Run(ctx, summaryInterval)
	for _, current := range servers {
		current.ErrorLog = observability.ServerErrors(log)
		surface := "backend"
		if current == management {
			surface = "management"
		}
		if current == public {
			surface = "browser"
		}
		current.Handler = tracker.Wrap(surface, current.Handler)
	}
	finished := make(chan error, len(servers))
	for _, current := range servers {
		go func(current *http.Server) {
			if current.TLSConfig != nil {
				finished <- current.ListenAndServeTLS("", "")
			} else {
				finished <- current.ListenAndServe()
			}
		}(current)
	}
	log.Info("service_started", "listen", server.Addr, "mtls", server.TLSConfig != nil)
	failed := false
	select {
	case err = <-finished:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("service_failed")
			failed = true
		}
	case <-ctx.Done():
	}
	cancel()
	shutdown, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	for _, current := range servers {
		_ = current.Shutdown(shutdown)
	}
	if healthDone != nil {
		<-healthDone
	}
	if playerDone != nil {
		<-playerDone
	}
	log.Info("service_stopped")
	if analyticsDone != nil {
		<-analyticsDone
	}
	if failed {
		closeRegistry()
		_ = store.Close()
		os.Exit(1)
	}
}

// Backend traffic carries decoded account credentials. Require the same hybrid
// policy as transport; conventional X.509 certificates still authenticate peers.
func backendTLS(pair tls.Certificate, roots *x509.CertPool) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13,
		CurvePreferences: []tls.CurveID{tls.SecP384r1MLKEM1024},
		Certificates:     []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}
}
