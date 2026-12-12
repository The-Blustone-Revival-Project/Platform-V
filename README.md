# Platform-V Account Service

Go implementation of guest registration and account login for the Blustone revival. Transport terminates the public PV encryption protocol and forwards decoded forms to this private backend. Service discovery remains a separate service.

Implemented routes:

| Route | Behavior |
| --- | --- |
| `POST /v2/account/RegisterGuest` | Creates a new guest and returns account credentials and the selected game server URL. |
| `POST /v2/account/Login` | Validates PVID and `vs_token`, then returns the existing credentials and selected game server URL. |
| `GET /healthz` | Process liveness. |
| `GET /readyz` | SQLite availability. |

Game login, SNS binding, nickname management, profile uploads, account deletion, and discovery are outside this initial implementation. Fields for these future features have explicit empty or zero defaults in the account response.

Discord is the next planned login provider. Natara will provide account management through Discord DMs, including revocation, deletion and data export. These capabilities are not implemented yet; see [provider and credential lifecycle decisions](docs/account-lifecycle.md).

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

`vs_token` and `otp` are independently generated from 32 cryptographically random bytes, encoded as 44-character padded standard Base64. Ordinary login preserves `vs_token` but issues a new OTP, immediately replacing the previous OTP for that PVID. OTP has an absolute configurable lifetime, defaulting to 30 days; activity does not extend it. `vs_token` is stored as a SHA-256 verifier; OTP is encrypted using AES-GCM and the account storage key, with its expiry authenticated alongside the account identity. OTP validation is available to future internal integrations through the account service interface; no account-validation HTTP route is exposed yet. Game services must enforce this authority's current OTP to reject superseded credentials during gameplay.

Guest registration's retry behavior belongs to transport. Enable `replay_guard` explicitly for that route. Within transport's replay retention policy, the same verified request in the same transport context returns its cached account credentials. A new transport context allows another registration. Uncertain or expired cached outcomes follow transport's authenticated recovery behavior; this backend does not silently create an account on behalf of transport recovery.

## Configuration and operations

| Environment variable | Default / purpose |
| --- | --- |
| `LISTEN_ADDR` | `:8090` |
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
go run ./cmd/devkey -out .secrets/accounts.key
```

Set the environment variables above before running `go run ./cmd/platformv`. Tests cover credential encoding, persistence, wrong-key startup, credential failures, concurrent creation, retained ID reservations and log redaction.

Source layout: `internal/accounts` owns account rules, `internal/storage` supplies SQLite, `internal/httpapi` maps native-compatible forms and responses, and `cmd/platformv` configures and runs the service. The implementation uses the documented account contract; no decompiled source or client binaries are distributed here.

See [initial validation and its boundaries](docs/validation.md) for the native client and transport test results. Initial optional account defaults include country `US`, zero purchase counters, and empty profile/email/web credentials; these are restoration defaults rather than populated account features.

Licensed under [GPL-3.0-only](LICENSE).
