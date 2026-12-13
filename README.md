# Platform-V Account Service

Go implementation of guest/Discord accounts and internal Natara player/server management for the Blustone revival. Transport terminates the public PV encryption protocol and forwards decoded forms to this private backend. Platform-V also implements pre-session service discovery, with the public hop forwarded by transport.

Implemented routes:

| Route | Behavior |
| --- | --- |
| `POST /launcher/GetBaseInfo` | Echoes the installed resource version and publishes the current server catalog/platform entry points. |
| `POST /v2/account/RegisterGuest` | Creates a new guest and returns account credentials and the selected game server URL. |
| `POST /v2/account/Login` | Validates PVID and `vs_token`, then returns the existing credentials and selected game server URL. |
| `GET /healthz` | Process liveness. |
| `GET /readyz` | SQLite availability. |

Gameplay login/backends, generic SNS binding, nickname management, direct photo uploads remain outside this service. The optional player iteration adds Discord login/linking, copied Discord photos, freeze/revocation, PV export/deletion and outbound external-request notifications. Other unpopulated native account fields retain explicit empty or zero defaults.

Discord and Natara player-account functions are implemented behind the optional `compose.players.yaml` configuration; see [player services and deployment](docs/player-services.md) and [credential lifecycle](docs/account-lifecycle.md). Real Discord/provider and native My Info acceptance remain outstanding. The **server registry management API is also implemented**: [Natara integration guide](docs/natara-api.md), [OpenAPI contract](docs/natara-openapi.json).

[Player self-service planning](docs/player-self-service-plan.md) records account freezes, Discord-created linked accounts, PV-only data-request guarantees and the proposed outbound-mail boundary, including operator choice of an email service or a free personal Gmail account. Concrete SMTP/Gmail settings and implemented behavior are in the player-services guide.

The approved [server registry and Natara management decisions](docs/server-registry-decisions.md) cover ownership, multilingual ordering, preferred servers, health checks and display status. Enable `compose.natara.yaml` alongside the base Compose file to use the durable registry and its separate mTLS listener. Without that opt-in, the account service retains startup-file routing. Do not expose the management listener through public transport.

When enabled, elevated Server Owners register/manage their own worlds; PV Owners control role elevation, reassignment, promotions and language policy. Manual maintenance uses a nullable start date/time: it can start immediately or be scheduled, and continues until cleared. Health checks automatically impose maintenance after configurable failures and never clear the manual start. New is never automatic on registration. The client catalog honors configured language grouping/order, deduplicates multilingual worlds, and keeps recommendation independent of display status.

See [service discovery and transport deployment](docs/discovery.md) for GetBaseInfo, its per-request resource-version echo, live maintenance configuration, registry integration and the private Docker network overlays.

## Run with Docker

1. Edit [config/servers.json](config/servers.json). Set each server's public **transport** URL and resource version. The example URL must be replaced. `nickname_confirmed` defaults to false; nickname confirmation itself is not implemented yet.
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

Compose publishes no host ports. Join the adapter and account containers to the same private Docker network and route the two account paths to `https://accounts:8090` with backend mTLS configured. The existing transport demo defaults still point at its demo backend; deploy a real routes file. See [transport integration](docs/transport.md).

The key generator refuses to replace an existing key. Preserve `.secrets/accounts.key` separately with backups of the `accounts-data` volume. Losing the key loses access to stored OTPs. Restore the matching database and key together; stop the account service before copying SQLite files, or use a SQLite-aware backup. Do not copy a live database file alone while WAL writes are possible.

## Account behavior

PVIDs are random nonzero unsigned 32-bit values, reserved transactionally with a unique constraint and bounded collision retries. Reservations survive later account deletion so IDs cannot be reassigned. Device identifiers are neither persisted nor used to recover accounts: a new registration can create a new guest on the same device.

`vs_token` and `otp` are independently generated from 32 cryptographically random bytes, encoded as 44-character padded standard Base64. Ordinary login preserves `vs_token` but issues a new OTP, immediately replacing the previous OTP for that PVID. OTP has an absolute configurable lifetime, defaulting to 30 days; activity does not extend it. `vs_token` is stored as a SHA-256 verifier; OTP is encrypted using AES-GCM and the account storage key, with its expiry authenticated alongside the account identity. Linked accounts additionally retain an AES-GCM-encrypted copy of vs_token so a verified Discord login can supply the stable client credential; unlinked guests retain only its verifier. Linked identity/request/outbox data is encrypted using the same external storage-key boundary. OTP validation is available to future internal integrations through the account service interface; the private mTLS `/internal/accounts/v1/validate` endpoint returns verified identity metadata to explicitly authorized game services. Game services must enforce this authority's current OTP to reject superseded credentials during gameplay.

Guest registration's retry behavior belongs to transport. Enable `replay_guard` explicitly for that route. Within transport's replay retention policy, the same verified request in the same transport context returns its cached account credentials. A new transport context allows another registration. Uncertain or expired cached outcomes follow transport's authenticated recovery behavior; this backend does not silently create an account on behalf of transport recovery.

## Configuration and operations

| Environment variable | Default / purpose |
| --- | --- |
| `LISTEN_ADDR` | `:8090` |
| `DISCOVERY_FILE` | Optional discovery settings path; base Compose sets `/config/discovery.json`. Reloaded per request. |
| `SQLITE_PATH` | `/data/accounts.db` |
| `STORAGE_KEY_FILE` | Required; file containing exactly 32 raw bytes. |
| `SERVERS_FILE` | `config/servers.json`; read once at startup. |
| `OTP_TTL` | `720h` (30 days). Positive whole-second Go duration, e.g. `168h` for seven days. Zero, negative, fractional-second and malformed values fail startup. Applies to newly issued OTPs after restart; existing expiries are retained. |
| `TLS_CERT_FILE` | Required backend server certificate. |
| `TLS_KEY_FILE` | Matching server private key. |
| `TLS_CLIENT_CA_FILE` | Trusted adapter client certificate CA. |
| `ALLOW_INSECURE_HTTP` | Default disabled; literal `true` permits plaintext only when no TLS files are supplied, for isolated test harnesses. Compose does not enable it. |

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

Source layout: `internal/accounts` owns account rules, `internal/storage` supplies account SQLite storage, `internal/httpapi` maps native-compatible account forms and responses, `internal/discovery` publishes the launcher catalog, `internal/registry` owns the administrative API/durable registry/health worker, `internal/player` owns Discord OAuth, linked lifecycle, photos, Natara self-service and the SMTP outbox, and `cmd/platformv` configures the listeners. `cmd/natara-client` is a TLS-capable reference bot client. The implementation uses the documented account contract; no decompiled source or client binaries are distributed here.

See [initial validation and its boundaries](docs/validation.md) for the native client and transport test results. Initial optional account defaults include country `US`, zero purchase counters, and empty email/web credentials and empty profile URLs when no copied image exists; these are restoration defaults rather than populated account features.

Licensed under [GPL-3.0-only](LICENSE).

[Client web-login simulation](docs/web-login-simulation.md) records the successful hosted-login handoff and the remaining real Discord integration checks.

[Discord application setup](docs/discord-app-setup.md) describes operator registration for PV OAuth login.

[Player services and deployment](docs/player-services.md) covers the implemented optional Discord/Natara account iteration, Gmail or SMTP-provider setup, freeze policy, profile images and request progress. Real provider/client acceptance boundaries are listed there.

Player exports include owned server records. Deletion anonymizes those records while retaining IDs; logs follow retention policy. Game validation supplies the Natara-configurable Discord display name and PV photo URL. Partner notification previews: [export](docs/email-examples/export.html), [deletion](docs/email-examples/deletion.html).

[Game-server validation integration](docs/game-server-validation.md) explains PVID/OTP requests, per-game mTLS provisioning, certificate rotation, failure handling and the reference client.


[Natara notifications](docs/natara-notifications.md) implements the durable, encrypted pull outbox, explicit player consent, suspension/maintenance events, scheduled reminders, worker leases and acknowledgements. Pending notices expire after five minutes by default (`NOTIFICATION_TTL`). Discord delivery remains the separate Natara bot’s responsibility.
