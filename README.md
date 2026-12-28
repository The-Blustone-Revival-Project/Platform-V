# Platform-V Account Service

[Execution modes](docs/execution-modes.md)

Go implementation of guest/Discord accounts and internal Natara player/server management for the Blustone revival. Transport terminates the public PV encryption protocol and forwards decoded forms to this private backend. Platform-V also implements pre-session service discovery, with the public hop forwarded by transport.

Implemented routes:

| Route | Behavior |
| --- | --- |
| `POST /launcher/GetBaseInfo` | Echoes the installed resource version and publishes the current server catalog/platform entry points. |
| `POST /v2/account/RegisterGuest` | Creates a new guest and returns account credentials and the selected game server URL. |
| `POST /v2/account/Login` | Validates PVID and `vs_token`, rotates OTP, and returns the selected game server configuration. |
| `POST /account/ConfirmNickname` | Validates PVID/OTP and atomically confirms a unique filtered nickname. |
| `POST /account/Unregister` | With player services enabled, validates PVID/OTP and deletes the account through the durable privacy workflow. |
| `POST /pv_tracker/MarkAP` | Compatibility acknowledgement; does not read or retain event payloads. |
| `POST /push/GetOption`, `POST /push/SetOption` | Read/update game notification choices shared with Natara. See [DM delivery](docs/game-notification-preferences.md). |
| `GET /healthz` | Process liveness. |
| `GET /readyz` | SQLite availability. |

Gameplay login/backends, generic SNS binding and direct photo uploads remain outside this service. Native nickname confirmation and trusted Natara nickname assignment are implemented; see [nickname API and policy](docs/nicknames.md). The optional player iteration adds Discord login/linking, copied Discord photos, the shared recovered guest avatar, freeze/revocation, PV export/deletion and PV-only data requests. Other unpopulated native account fields retain explicit empty or zero defaults.

Discord and Natara player-account functions are implemented behind the optional `compose.players.yaml` configuration; see [player services and deployment](docs/player-services.md) and [credential lifecycle](docs/account-lifecycle.md). The portable [static account pages and Caddy deployment](docs/web-hosting.md) are implemented. Login, My Info, completion, export, support and maintenance each have independent static HTML in English, Korean, Japanese and both Chinese variants. Real Discord browser/embedded login and live PV credential acceptance passed in the temporary test environment; native My Info and gameplay acceptance remain separate checks. The **server registry management API is also implemented**: [Natara integration guide](docs/natara-api.md), [OpenAPI contract](docs/natara-openapi.json).

[Player self-service planning](docs/player-self-service-plan.md) records account ownership, lifecycle and PV-only data-request scope. Partner-server cooperation is deferred to a future authenticated API; no email subsystem is included.

The approved [server registry and Natara management decisions](docs/server-registry-decisions.md) cover ownership, multilingual ordering, preferred servers, health checks and display status. Enable `compose.natara.yaml` alongside the base Compose file to use the durable registry and its separate mTLS listener. Without that opt-in, the account service retains startup-file routing. Do not expose the management listener through public transport.

Server owners can configure [world news, community, guides and support links](docs/world-web-links.md) through Natara. Successful login selects the world links and restores PV support when no world customer-service override is set.

Registry-backed worlds also require [current-owner operator agreement acceptance](docs/operator-agreement.md) before going online. Configure the published agreement in platform settings and obtain explicit acceptance through Natara; missing configuration fails closed, including for existing worlds.

When enabled, elevated Server Owners register/manage their own worlds; PV Owners control role elevation, reassignment, promotions and language policy. Manual maintenance uses a nullable start date/time: it can start immediately or be scheduled, and continues until cleared. Health checks automatically impose maintenance after configurable failures and never clear the manual start. New is never automatic on registration. The client catalog honors configured language grouping/order, deduplicates multilingual worlds, and keeps recommendation independent of display status.

See [service discovery and transport deployment](docs/discovery.md) for GetBaseInfo, its per-request resource-version echo, live maintenance configuration, registry integration and the private Docker network overlays.

## Run with Docker

For image hosting, unlinked accounts use `/profiles/default-v1.png` from the static site or public player listener. Guest-only deployments without discovery or `PLAYER_PUBLIC_URL` must set `DEFAULT_PROFILE_URL` to the public HTTPS asset URL. Shared artwork is never part of account photo cleanup. See [photo policy](docs/player-services.md#photos-and-retention).

1. Edit [config/servers.json](config/servers.json). Configure the required transport adapter certificate URIs, each server's public **transport** URL and its resource version. Replace the example URL. Nickname confirmation belongs to each account.
2. Provision `.secrets/pki/accounts.crt`, `.secrets/pki/accounts.key`, and `.secrets/pki/ca.crt`. The server certificate must cover DNS name `accounts`; the CA bundle trusts authorized adapters. For local testing only, transport's updated `devcert` tool generates these files alongside its adapter identities (run from the transport repository):

   ```sh
   go run ./cmd/devcert -out ../platformv/.secrets/pki
   ```

   These development certificates expire after seven days and are not a production CA. Give the adapter its generated client certificate/key and CA bundle through deployment secrets. Never mount the CA private key into running services.

3. Generate the account storage key once:

   ```sh
   docker compose --profile tools run --build --rm keygen
   ```

4. Start the service:

   ```sh
   docker compose up -d --build accounts
   docker compose logs -f accounts
   ```

Compose publishes no host ports. Join the adapter and account containers to the same private Docker network and route the configured account paths to `https://accounts:8090` with backend mTLS configured. The existing transport demo defaults still point at its demo backend; deploy a real routes file. See [transport integration](docs/transport.md).

The key generator refuses to replace an existing key. Preserve `.secrets/accounts.key` separately with backups of the `accounts-data` volume. Losing the key loses access to encrypted OTPs, linked credentials and player-service documents. Restore the matching database and key together; stop the account service before copying SQLite files, or use a SQLite-aware backup. Do not copy a live database file alone while WAL writes are possible.

## Account behavior

PVIDs are random nonzero unsigned 32-bit values, reserved transactionally with a unique constraint and bounded collision retries. Reservations survive later account deletion so IDs cannot be reassigned. Device identifiers are neither persisted nor used to recover accounts: a new registration can create a new guest on the same device.

`vs_token` and `otp` are independently generated from 32 cryptographically random bytes, encoded as 44-character padded standard Base64. Ordinary login preserves `vs_token` but issues a new OTP, immediately replacing the previous OTP for that PVID and game. Set `LOGIN_EXCLUSIVITY=platform` to invalidate other games on login too. See [game sessions and deployment](docs/game-sessions.md). OTP has an absolute configurable lifetime, defaulting to 30 days; activity does not extend it. `vs_token` is stored as a SHA-256 verifier; OTP is encrypted using AES-GCM and the account storage key, with its expiry authenticated alongside the account identity. Linked accounts additionally retain an AES-GCM-encrypted copy of vs_token so a verified Discord login can supply the stable client credential; unlinked guests retain only its verifier. Linked identity/request/outbox data is encrypted using the same external storage-key boundary. OTP validation is implemented through the account service interface; the private mTLS `/internal/accounts/v1/resolve-player-context` endpoint returns verified identity metadata to explicitly authorized game services. Game services ask PV to validate protected operations. Only the stock equipment promotion without an OTP accepts a world-scoped adapter association.

Guest registration's retry behavior belongs to transport. Enable `replay_guard` explicitly for that route. Within transport's replay retention policy, the same verified request in the same transport context returns its cached account credentials. A new transport context allows another registration. Uncertain or expired cached outcomes follow transport's authenticated recovery behavior; this backend does not silently create an account on behalf of transport recovery.

## Configuration and operations

Optional [logging and analytics](docs/analytics.md) provides a PV dashboard with
Grafana, Loki and Alloy. Run its standalone Compose overlay, or reuse Transport's
existing monitoring stack. Basic JSON/Docker logging works without analytics.

| Environment variable | Default / purpose |
| --- | --- |
| `LISTEN_ADDR` | `:8090` |
| `LOG_LEVEL` | `info`; `debug`, `info`, `warn`, `error`. Request analytics requires info/debug. |
| `LOG_SUMMARY_INTERVAL` | `60s`; `0` disables periodic process counters. |
| `DISCOVERY_FILE` | Optional discovery settings path; base Compose sets `/config/discovery.json`. Reloaded per request. |
| `SQLITE_PATH` | `/data/accounts.db` |
| `STORAGE_KEY_FILE` | Required; file containing exactly 32 raw bytes. |
| `SERVERS_FILE` | `config/servers.json`; read once at startup. |
| `GEOLITE_CITY_FILE` | Optional local GeoLite2 City MMDB for automatic Activity Supply times, e.g. `/config/geoip/GeoLite2-City.mmdb`. See [profile flags and local supply times](docs/natara-profile-country.md). |
| `OTP_TTL` | `720h` (30 days). Positive whole-second Go duration, e.g. `168h` for seven days. Zero, negative, fractional-second and malformed values fail startup. Applies to newly issued OTPs after restart; existing expiries are retained. |
| `TLS_CERT_FILE` | Required backend server certificate. |
| `TLS_KEY_FILE` | Matching server private key. |
| `TLS_CLIENT_CA_FILE` | Trusted adapter client certificate CA. |
| `ALLOW_INSECURE_HTTP` | Allows an HTTP public profile origin in isolated labs. The private adapter listener always requires mTLS. |

Set all three TLS variables together. Backend mTLS requires TLS 1.3 with hybrid P-384 + ML-KEM-1024 key establishment and rejects classical-only peers. Use the updated transport build; older TLS stacks may not support this group. Use a dedicated trusted-adapter CA: any client certificate accepted by that CA can call these handlers. Public access must pass through transport. See [cryptographic policy](docs/cryptography.md) for the authentication and storage boundaries.

Logs are JSON on stdout: route, result code, duration and a validated transport correlation ID. Credentials, request/response bodies, PVIDs and device IDs are omitted. Compose bounds local logs to three 10 MB files. SQLite holds durable account data, not response caches; transport maintains the replay ledger and encrypted cached responses in its own session store.

The SQLite adapter uses one connection, WAL and full synchronous commits. Run one account service process per SQLite database. Replace `accounts.Repository` for another datastore rather than mounting one SQLite database into multiple service replicas. The account domain and HTTP layer do not depend on SQLite.

## Development

With Go installed:

```sh
go test ./...
go vet ./...
python tools/generate_natara_openapi.py
go run ./cmd/devkey -out .secrets/accounts.key
```

Set the environment variables above before running `go run ./cmd/platformv`. Tests cover credential encoding, persistence, wrong-key startup, credential failures, concurrent creation, retained ID reservations and log redaction.

Source layout: `internal/accounts` owns account rules, `internal/storage` supplies account SQLite storage, `internal/httpapi` maps native-compatible account forms and responses, `internal/discovery` publishes the launcher catalog, `internal/registry` owns the administrative API/durable registry/health worker, `internal/player` owns Discord OAuth, linked lifecycle, photos, Natara self-service and the Natara notification queue, and `internal/observability` supplies safe operational logging, and `cmd/platformv` configures the listeners. `cmd/natara-client` is a TLS-capable reference bot client. The implementation uses the documented account contract; no decompiled source or client binaries are distributed here.

See [initial validation and its boundaries](docs/validation.md) for the native client and transport test results. Initial optional account defaults include country `US`, zero purchase counters, and empty email/web credentials and empty profile URLs when no copied image exists; these are restoration defaults rather than populated account features.

## Documentation

See the [project TODO](TODO.md) for requested follow-up work, including the export
signing review and reusable [service-policy drafting](docs/policy-planning.md).

| Guide | Purpose |
| --- | --- |
| [Discovery](docs/discovery.md) and [transport](docs/transport.md) | Public routes, private backend connectivity and resource-version handling. |
| [Player services](docs/player-services.md) | Discord login/linking, lifecycle, photos, statistics and PV-only privacy requests. |
| [Discord application setup](docs/discord-app-setup.md) | Register and configure the OAuth application. |
| [Natara implementation handoff](docs/natara-implementation-handoff.md) | End-to-end brief for implementing the separate Discord chatbot. |
| [Natara API](docs/natara-api.md) and [OpenAPI](docs/natara-openapi.json) | Internal server/player management contracts. |
| [Chat API usage](docs/chat-pv-api-usage.md) | Which private PV operations Chat currently consumes, optional workers and missing integrations. |
| [Game-server validation](docs/game-server-validation.md) | PVID/OTP validation, mTLS certificates and failure handling. |
| [Static web hosting](docs/web-hosting.md) | Localized account/maintenance pages, browser authorization and Caddy/CDN deployment. |
| [Service messages](docs/service-message-queue.md) | Audience-isolated Chat/game erasure tasks and the shared queue engine. |
| [Notifications](docs/natara-notifications.md) | Consent, expiring notifications and Natara's delivery authorization worker. |
| [Signed exports](docs/signed-exports.md) | Required export signatures, keys and offline verification; no import feature. |
| [Device analytics](docs/device-analytics.md) | Optional period-scoped collection and thresholded device reports. |
| [Logging and analytics](docs/analytics.md) | Basic Docker logs and optional Grafana/Loki/Alloy monitoring. |
| [Validation](docs/validation.md) and [client simulation](docs/web-login-simulation.md) | Completed checks and remaining provider/client acceptance. |

## License

Platform-V's repository-authored code, documentation and configuration are licensed
under the **GNU General Public License, version 3 only (GPL-3.0-only)**. You may
redistribute and modify them under those terms. The software is provided without
warranty; see the complete [license](LICENSE).

Exception: the adapted [service-policy templates and operator guide](docs/policies/README.md)
are **CC BY-SA 4.0**, with Automattic attribution and their own license notice.
The policy text in their [static HTML versions](web/site/policies/terms.html)
uses that same license; the renderer and styling remain GPL-3.0-only. These are
review drafts, not the published policies of any deployment.

Retain third-party notices and licenses when distributing dependencies or container
images. Maintenance artwork provenance and licensing are recorded in
[ASSETS.md](web/site/maintenance/ASSETS.md). Optional monitoring components retain
their upstream licenses, as described in [analytics](docs/analytics.md).

Maintenance pages support both site-root and nested-prefix static hosting. Their animation keeps persistent image layers instead of repeatedly changing image URLs. Run `npm --prefix web run test:maintenance` to check page paths, locale navigation and cache-eviction resilience. Production-specific configuration, custom artwork and operator records are maintained separately from this public application repository.

Browser hosting can optionally separate authentication with `LOGIN_PUBLIC_URL` (defaults to `PLAYER_PUBLIC_URL`). Discord sign-in and guest-link OAuth use that origin; My Info, exports and support remain on `PLAYER_PUBLIC_URL`. See [split browser origins](docs/web-hosting.md#separate-login-and-account-origins).

Game-notification settings are documented in [the native/Natara preference guide](docs/game-notification-preferences.md). This does not register push tokens or enable game-message delivery.

### Mail

See [world and platform mail](docs/mail.md) for native routes, publisher permissions, SQLite storage and the synchronous inventory grant contract.

See [Player support](docs/contact.md) for contact form setup, retention and the pending email worker contract.
