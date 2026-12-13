# Initial account acceptance — 2026-12-12

The implemented scope is two account handlers and transport's explicit guest replay policy. Gameplay and production discovery are not part of this acceptance.

| Check | Outcome |
| --- | --- |
| Go unit/integration tests and vet | Passed for Platform-V and the affected transport project. |
| Linux Go race tests | Passed for Platform-V. |
| SQLite reopen | Preserved credentials; incorrect storage key rejected. |
| Concurrent account creation | Unique PVIDs; deleted account ID reservation cannot be reused. |
| Credential storage and logging | Raw credentials absent from SQLite/WAL scans and service log tests. |
| Two real transport adapters, one session service | Concurrent identical guest requests returned identical credentials; backend account count increased once. |
| New transport context, same device/form | Created a different guest account. |
| Encrypted login | Returned stable credentials; wrong token returned account error 2005. |
| Docker | Image built; Compose started; readiness 200; registration/login and restart persistence passed. |
| Native instrumented client | Guest registration succeeded; subsequent cold launches used persisted credentials and received successful login responses. |

The native test used a separately installed lab package derived from a copy of the installed instrumented APK. Only the copied manifest's package/authorities and local signing changed; native library bytes were retained. The existing instrumented application's data was preserved. Local temporary discovery and real shared-key exchange/transport were used. No original servers were needed.

Native login exposed a compatibility issue during testing: `is_over_write` is a one-byte string containing NUL for false. Validation now accepts that specific ignored field representation; other scalar fields still reject NULs. A regression test covers it.

On cold launch, the client first attempted login with an unconfigured server selection and received 2006, then automatically attempted its configured server and received success. This implementation intentionally rejects unconfigured server IDs; it does not yet provide an account-only login without a selected configured game server.

The lab used resource version zero and `nickname_confirmed=true` to isolate account parsing and persistence. The client advanced to its resource/data-loading UI; no `/lobby/Enter` was observed. This does not validate resource updates, nickname confirmation, game login, gameplay, or the production discovery contract. Auxiliary tracker calls received a temporary authenticated code-3 response because those services are not implemented.

The executable tests live beside the relevant packages. Private lab scripts, APK copies, keys, credentials and request-event evidence remain in ignored local tooling directories and are not distribution assets.

## Internal TLS hardening follow-up

After the initial account acceptance, internal TLS was changed to require TLS 1.3 with `SecP384r1MLKEM1024` hybrid key establishment. Live handshake tests passed in both projects, including rejection of classical-only peers and missing client identities; transport also rejected TLS 1.2. Full Go tests and vet passed after the change.

The updated account image started with Compose-provided mTLS secrets. A Go client using transport's actual TLS configuration helper connected to the account container, verified the negotiated hybrid group, and completed registration plus login with the native NUL-byte form flag. No database migration or credential regeneration was required. The earlier native app check establishes the account wire contract; the follow-up Docker check establishes the updated internal connection. Certificate authentication remains conventional as described in the cryptographic policy.


## OTP lifecycle follow-up

Subsequent policy replaces the initial stable-OTP behavior: successful logins now rotate OTP, while preserving `vs_token`. Tests cover default 30-day expiry, custom lifetime, exact expiry boundary, renewal after expiry, failed-login preservation, persistent expiry, timestamp integrity and automatic legacy-schema migration. Earlier stable-OTP acceptance records describe the previous checkpoint, not current behavior.

## Natara server-management acceptance — 2026-12-13

The implemented control API has 15 operations across 11 paths, documented in `natara-api.md` and `natara-openapi.json`. The registry and background health worker are explicitly enabled through the Natara configuration/Compose overlay. Player-account management and full discovery remain separate work.

Go tests and vet passed. Linux race tests passed. Tests cover role elevation/demotion and last-PV-owner protection; ownership/transfer; immutable IDs/tombstones; manifest reservations; concurrent retry deduplication; optimistic revisions; malformed/ambiguous JSON; certificate scope separation; multilingual order/deduplication/preferences; New expiry/status precedence; health hysteresis, manual maintenance and stale probe rejection; real HTTPS probes, redirects and private-address restrictions; and durable restart/bootstrap behavior.

A separate Docker project used synthetic Discord identities and temporary PKI. Real hybrid mTLS calls verified that Natara can elevate an owner and register a server idempotently, an adapter certificate cannot manage the registry, discovery has catalog-only access, server owners cannot grant Crowded, and owner-controlled maintenance persists across successful health probes. Configurable actual probes admitted the server after the recovery threshold. Registry URL/resource/CDN configuration reached the account backend without restart; maintenance rejected entry before account creation. New without an expiration was unlimited.

The non-root `natara-client` Docker image completed a GET and stdin JSON mutation. Restarting the PV container retained roles, records, promotion and policy. Private keys, synthetic runtime databases and integration probes remain under ignored local tooling; they are not documentation fixtures or distribution assets. Temporary test services are stopped after validation.


## Scheduled maintenance revision

The unreleased v1 manual-maintenance flag is replaced by nullable `maintenance_starts_at`, with read-only `manual_maintenance_active` in server views. Tests cover a timezone-bearing scheduled start, exact boundary, catalog and account-admission state, indefinite duration, persistence, explicit clear, healthy-probe independence, rescheduling, idempotent immediate-start retries, malformed/date-only inputs and migration of prior stored flags. The guide and OpenAPI reflect this revision.

The updated Docker deployment also passed real-mTLS scheduling with a Japanese UTC offset: the API normalized the start to UTC, admitted the server before it, reported active maintenance and rejected new account entry after it, then restored availability when explicitly cleared. Temporary test records/services were removed after verification.


## Player-management iteration — 2026-12-13

Windows Go tests and vet passed for the optional Discord/player iteration. New cases cover browser-cookie/state binding and callback replay refusal; credential-proven guest linking and retained PVID/history; linking rejection after freeze; sign-out-all and stale login/epoch races; freeze expiry without OTP revival; explicit photo copying, versioned URLs and cleanup; own-account/certificate isolation; PV export/deletion and permanent PVID reservations; conservative legacy history; method-neutral external progress, bounded retries and retention. Registry cases cover reversible Disabled, private contact history and old `deleted:true` migration. A local TLS SMTP relay exercised actual STARTTLS, AUTH LOGIN, message submission and stable Message-ID, without sending external mail.

The production Docker image built and the non-root service ran with a disposable account/registry volume and local test certificates. A real Go mTLS peer confirmed the sole required hybrid group, rejected an adapter certificate on player management, registered a contact-bearing server, observed real health recovery, created a guest, received hosted-login URL records and minted an authenticated linking ticket. PV Owner freeze blocked login; unfreeze retained vs_token. Disabling blocked admission, re-enabling kept the ID, and public support/OAuth-start routes responded correctly. Restarting the container retained guest credentials and registry state. These checks used a placeholder Discord secret and did not contact Discord. Only the `pv-players-lab` project and its label-verified disposable volume were removed afterward.

Private scripts/certificates/synthetic credentials are under ignored `.tools/players-probe` and related local lab files. Nothing was pushed or released. Real Discord authorization/MFA, provider SMTP acceptance (including Gmail/Azure), and the native My Info guest-linking callback remain acceptance boundaries. Game-side enforcement of current OTP and synchronization of updated photo URLs into game-owned profiles remain responsibilities of the game integration; they are not implied by passing account-service tests.

Final Linux `go test -race ./...` passed for the player iteration, including the local STARTTLS/SMTP protocol test; final Windows tests and vet also passed. The generated Natara OpenAPI contains 20 paths and 25 operations with all local schema references resolved.


## Owned servers, display identity and partner notices — 2026-12-13

Tests cover export of owned server rows; durable account/registry erasure, reserved IDs, immutable anonymized rows, cleared references and identifying retry replies; audit-log preservation; last-PV-owner protection; blocking recreation while deletion is Pending; source Discord names and Natara overrides; and validation responses containing only PVID, effective display name and photo URL. Wrong validation scope and frozen OTP are refused. Template tests and the existing local TLS SMTP protocol test cover the new HTML/plain-text notifications.

A disposable Docker deployment with a dedicated locally signed game certificate confirmed the `/internal/accounts/v1/validate` route over real required hybrid mTLS: a validation-scoped identity received metadata, a management-only identity was rejected, and frozen credentials returned 401. No real Discord user or external email recipient was involved. Partner notification HTML previews were rendered locally and inspected; this does not claim Outlook/Gmail rendering acceptance. The generated internal OpenAPI now contains 22 paths and 27 operations.

Final Windows tests/vet and Linux race tests passed for the owned-server/display-identity/template changes. The current production Docker image built successfully. The isolated `pv-identity-lab` containers and label-verified test volume were removed; email screenshots and private test identities remain excluded from Git.

## Account error compatibility follow-up

See [native account error behavior](account-error-behavior.md). A successful response without OTP did not show a suspension UI; code 2006 caused rapid automatic retries. This investigation leaves production responses unchanged and narrows, rather than validates, their client compatibility. Pre-game server selection was observed, but an authenticated maintenance server-switch flow remains unverified.

## Account error-response finalization — 2026-12-13

Current account error policy is in [account-error-behavior.md](account-error-behavior.md); it supersedes older result-code examples above. All Go tests and vet passed. New failure-path tests cover typed/non-null responses, registration without fabricated identity, secret redaction, admission without issuance/rotation, freeze credential verification and log-code accuracy. The rebuilt service's unavailable-server guest registration returned encrypted code 3 with empty object data in the isolated BlueStacks package and displayed the controlled sign-in-again/Exit screen. Tracker success was used as a control. Full warm-game recovery remains a later gameplay integration test and does not block this account error contract.

## GetBaseInfo and transport integration — 2026-12-13

Implemented optional `DISCOVERY_FILE` runtime (enabled by base Compose). Discovery echoes the request's installed resource version as uint64, including zero, never a selected world's resource version. Server-specific `new_res_ver` remains in RegisterGuest/Login; an account regression test explicitly checks a world requiring version 77 when the client submits 123. Registry Catalog is read on each request when enabled; startup static servers supply the documented fallback. Platform settings are validated at startup and reloaded per request; maintenance/empty registry returns outer 1002 without requesting a resource update. The config directory mount permits atomic file replacement.

Both project test suites and vet passed. Discovery tests exercise exact integers through uint64 maximum, malformed/duplicate inputs, live maintenance/config/catalog changes, catalog outage and empty directory. Transport tests check published route profiles: unprotected discovery, one envelope, no replay guard; registration guarded and Login unguarded. Compose base/overlay schemas validate in both projects.

Rebuilt real adapter and PV binaries passed a loopback integration test through the actual hybrid mTLS backend connection with **no session service running**: pre-key-exchange request, versions 0/1634683/9007199254740993/uint64 maximum echoed exactly, current static server name/status, a single envelope, next-request maintenance toggles and invalid-version rejection. Private evidence: `.tools/discovery-smoke/smoke.py`, `run-ars05cvj`. An initial probe hit a startup connection race; waiting for the private backend listener corrected the harness readiness check.

Built `blustone-platformv-discovery-check:local` and exercised the real non-root, read-only Docker runtime with dropped capabilities, ephemeral SQLite/tmpfs and loopback-only port. Discovery returned the exact large resource version and static catalog. Test container stopped/removed; no live deployment or Git push was performed. Private smoke code: `.tools/discovery-smoke/docker_smoke.py`. This qualifies discovery/backend transport plumbing, not complete client gameplay/resource-download behavior or real Discord sign-in.

## Completed notification outbox and pre-commit audit — 2026-12-14

Implemented the agreed PV notification queue: encrypted SQLite persistence, explicit player consent, suspension events atomic with freeze, authenticated maintenance-entry notices, opt-in scheduled reminders, incident deduplication, dedicated notifications certificate scope, transactional claim/ack, lease recovery, and configurable five-minute expiry. Every delivery explicitly declares `delivery:dm`; public guild/channel broadcasts are not inferred or implemented. Natara's separate bot remains the Discord sender and must honor expiry/leases and Discord rate limits.

Tests cover rollback with freeze, database reopen while leased, stale/wrong worker acknowledgements, retry backoff, exact expiry boundary, custom TTL/lease cap, concurrent claims, consent, bad-credential suppression, post-expiry incident deduplication, schedule cancellation/rescheduling, scope isolation through the actual management router, malformed JSON, terminal ack idempotence and personal queue erasure. The OpenAPI generator now publishes the preferences and worker endpoints. Go tests and vet pass in both repositories; all PV Linux race tests pass in the Docker build image. The initial race harness used a noexec tmpfs and could not launch tests; rerunning with an executable temporary build directory resolved that infrastructure issue.

The staged-file audit excludes private keys, certificates, databases, original client binaries and private lab artifacts. Existing documented live acceptance limits remain: real Discord/OAuth and actual Natara delivery, original-server equivalence, and full warm-game client recovery are not asserted by these tests. No public notification or external provider message was sent; no release/tag/push was requested.
