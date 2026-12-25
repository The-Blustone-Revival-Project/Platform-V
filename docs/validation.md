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

Windows Go tests and vet passed for the optional Discord/player iteration. New cases cover browser-cookie/state binding and callback replay refusal; credential-proven guest linking and retained PVID/history; linking rejection after freeze; sign-out-all and stale login/epoch races; freeze expiry without OTP revival; explicit photo copying, versioned URLs and cleanup; own-account/certificate isolation; PV export/deletion and permanent PVID reservations; conservative legacy history; PV-only request scope and retention. Registry cases cover reversible Disabled, ownership history and old `deleted:true` migration.

The production Docker image built and the non-root service ran with a disposable account/registry volume and local test certificates. A real Go mTLS peer confirmed the sole required hybrid group, rejected an adapter certificate on player management, registered a contact-bearing server, observed real health recovery, created a guest, received hosted-login URL records and minted an authenticated linking ticket. PV Owner freeze blocked login; unfreeze retained vs_token. Disabling blocked admission, re-enabling kept the ID, and public support/OAuth-start routes responded correctly. Restarting the container retained guest credentials and registry state. These checks used a placeholder Discord secret and did not contact Discord. Only the `pv-players-lab` project and its label-verified disposable volume were removed afterward.

Private scripts/certificates/synthetic credentials are under ignored `.tools/players-probe` and related local lab files. Nothing was pushed or released. Real Discord authorization/MFA, the native My Info guest-linking callback remain acceptance boundaries. Game-side enforcement of current OTP and synchronization of updated photo URLs into game-owned profiles remain responsibilities of the game integration; they are not implied by passing account-service tests.

Final Linux `go test -race ./...` passed for the player iteration; final Windows tests and vet also passed. The generated Natara OpenAPI contains 20 paths and 25 operations with all local schema references resolved.


## Owned servers, display identity and partner notices — 2026-12-13

Tests cover export of owned server rows; durable account/registry erasure, reserved IDs, immutable anonymized rows, cleared references and identifying retry replies; audit-log preservation; last-PV-owner protection; blocking recreation while deletion is Pending; source Discord names and Natara overrides; and validation responses containing only PVID, effective display name and photo URL. Wrong validation scope and frozen OTP are refused.

A disposable Docker deployment with a dedicated locally signed game certificate confirmed the `/internal/accounts/v1/validate` route over real required hybrid mTLS: a validation-scoped identity received metadata, a management-only identity was rejected, and frozen credentials returned 401. No real Discord user or external email recipient was involved. The generated internal OpenAPI now contains 22 paths and 27 operations.

Final Windows tests/vet and Linux race tests passed for the owned-server/display-identity changes. The current production Docker image built successfully. The isolated `pv-identity-lab` containers and label-verified test volume were removed; private test identities remain excluded from Git.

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

## Signed-export attestation — 2026-12-14

Added an optional dedicated export signing key, signing at snapshot creation, stored flattened JWS packages, owner-only signed-export retrieval, current public-key publication and the export-sign keygen/offline-verification tool. Import and restoration remain absent. Existing plain retrieval and unsigned historical records remain compatible; historical snapshots are not silently re-signed. Key rotation preserves original stored packages, and personal-data deletion clears both plain and signed copies.

All Go tests and vet pass. Tests cover exact payload bytes (including formatting/large integers), tampered metadata/data/signatures, wrong keys/issuers, duplicate/trailing JSON, no-overwrite key/output handling, owner access, key rotation, unavailable historical signatures, public-key publication and deletion erasure. The real CLI generated a disposable test key/package and extracted identical verified bytes; independent Git/OpenSSL pkeyutl verification succeeded. Linux amd64 service/tool cross-builds and the combined signing Compose schema passed.

Docker runtime/image validation was unavailable in this run because the Docker engine was stopped. No production key was generated or configured, and no user export was sent. Private synthetic QA files remain ignored under .tools/export-sign-qa. Deployment and key archival instructions are in signed-exports.md.

## Native non-SDK web provider follow-up — 2026-12-14

The isolated Android client accepted synthetic hosted callbacks using sns_type 5 and 4, forwarding the exact supplied PVID/vs_token and obtaining authenticated account success. Discovery [0,4,5] still showed one Email Sign In entry. A control advertising only [0] also forwarded callback type 5 successfully, distinguishing callback dispatch from discovery/button filtering. No native SDK, real provider authorization or production ID change was introduced. Details and limits are in web-login-simulation.md.

## Static account frontend (2026-12-14)

Go tests cover ticket consumption, Secure/HttpOnly host-only cookies, session expiry/credential-epoch invalidation, exact-origin and CSRF checks, confirmed guest deletion, PV-only signed export without partner mail, concurrent one-use redemption, and hosted My Info link completion. Native completion now comes from a static page fetching a one-use browser API result; previous server-rendered callback tests are historical evidence, not acceptance of this new integration.

Caddy 2.11.9 configuration was validated with the official Windows binary (release SHA-512 checked). Headless Chromium verified five account pages at desktop/phone widths, the native bridge's JSON-string handoff using a synthetic bridge, export/deletion UI, all five maintenance languages, artwork loading and no horizontal overflow/page-script errors. Sensitive-route canary queries were absent from local Caddy logs. These frontend tests use explicitly synthetic API fixtures; real account authorization is exercised separately by Go tests. Real Discord OAuth, actual APK/browser cookie compatibility, external-browser downloads and complete native My Info behavior remain acceptance boundaries. Docker engine was unavailable for image/runtime testing during this pass.

The opt-in `TestStaticPagesWithLiveBrowser` also passed using real local HTTPS, real temporary SQLite/account services and a simulated Discord authorization server. Chromium consumed a native ticket, retained a Secure/HttpOnly browser cookie, created and downloaded a PV-only export in a second browser, linked the guest while preserving PVID, consumed the logout bridge result, and deleted the account through the confirmation UI. No real Discord account or original client data was used.

Maintenance simplification: replaced fingerprinted build output with readable native browser modules/CSS and stable image filenames. Removed the vendored build tree/import script and duplicate artwork; preserved GPL provenance, five languages and the real 2023-07-07 count-up. Stable assets now require revalidation instead of immutable caching.

## Independent localized documents (2026-12-14)

Verified all 30 canonical pages at phone and desktop widths in Chromium. With JavaScript disabled, localized login/My Info headings and maintenance explanations/artwork are already present. Runtime dates, validation messages and page-language headers were checked in all five locales. Maintenance preserves the real 2023-07-07 count-up and no longer loads a translation module or rewrites document title/headings. Go tests cover native-to-static language mapping, per-request discovery URL expansion without shared-config mutation, and locale preservation through guest linking/OAuth completion and export URLs. The live HTTPS browser integration passed using Japanese pages and a simulated provider with the real temporary SQLite service.

## PV-only privacy scope and removal of email (2026-12-14)

Removed outbound email code, templates/previews, provider configuration/secrets, queue delivery/retry logic and required server-email fields. The server-outcome assertion endpoint is not exposed. All new Natara and browser exports are PV-only; deletion dispatches no partner work. Existing retired player-document queue metadata is dropped when the document is next read/written, and old external-progress records are normalized to an empty compatibility list. Previously signed export packages remain byte-for-byte unchanged. Discord notification delivery through Natara is a separate, retained feature. Partner privacy automation is deferred to a future authenticated API.

## Optional operational analytics (2026-12-14)

`go test ./...` and `go vet ./...` pass. Linux Docker race tests passed for
observability, native account HTTP, discovery and player services. New monitoring
tests cover native failures returned as HTTP 200, OAuth failure/cancellation
categories, normalized private routes, canary credential/body/header/query
redaction, concurrent process counters, panic propagation and suppression of raw
HTTP-server diagnostics. Logger settings and summary interval bounds are tested.

Validated standalone/shared Compose overlays, the full Natara/player/web/analytics
combination, and the Transport network overlay. Official pinned Alloy and Loki
containers accepted the supplied configuration. Built the updated account image
and ran the standalone stack in an isolated QA project with temporary SQLite
data and generated test-only secrets. Grafana provisioned the dashboard and a
healthy Loki datasource. All 14 dashboard queries executed successfully against
live Loki, and Chromium rendered the dashboard without page-script errors.

Real QA registration, login, credential denial and discovery responses flowed
through Docker logs and Alloy into Loki. The denial had `result_code: 3` and a
failure outcome. Credential, device, private-path/query and excluded-container
canaries did not appear in collected logs. A second isolated PV project used the
shared overlay to send logs into the same existing Loki container over the private
shared network. Instance labels distinguished the two projects. This exercised
shared ingestion without changing a production Transport deployment.

Both account services remained ready and served discovery while Loki/Grafana and
the standalone collector were stopped. Monitoring is therefore outside the account
request dependency path. These checks cover operational integration, not real
Discord-provider acceptance, gameplay or long-duration log-retention enforcement.

## Publication clarity and licensing review (2026-12-15)

Confirmed the complete GPLv3 license and GPL-3.0-only headers on all 56 Go files. The README now states the license scope and points to dependency/asset notices; the static-web image also includes `/LICENSE`. Refreshed stale feature/deployment descriptions, removed residual mail-worker references, clarified transaction/deletion boundaries, and repaired legacy text encoding. All 21 Markdown documents passed local file-link checks, and source text passed strict UTF-8 decoding. `go test ./...`, `go vet ./...`, the static-web Docker build and the in-image license check passed. This pass changes documentation, comments, formatting and license packaging.

## Period-scoped device analytics (2026-12-15)

Full Go tests and vet pass. Linux race tests passed for the collector, account HTTP layer and runtime configuration. Tests exercise identifier deduplication, encrypted observations, whole-calendar startup gating, configurable thresholds, all-or-nothing breakdown suppression, independent period keys, expiry/disable cleanup, reporting failures, corrupt records, restart recovery, immutable policy snapshots, schedule changes, read-only API access, bounded asynchronous collection and stale queued observations. A discovery-specific debug-log regression covers successful forms and rejected query inputs.

Built and ran the account and aggregate-reporter Docker images with standalone Grafana/Infinity 4.0.0 in an isolated QA project. Before publication, the API and all five Grafana queries returned zero rows/points. An opt-in Go test generated three completed synthetic periods with 40 observed identifiers each; the reporter and dashboard returned exactly 21 approved category datapoints with the expected timestamps/counts. Chromium rendered the dashboard without page errors. Reporter mounts were verified read-only and contained no collection/key volumes. Query attempts to lower minimums or access collection records were rejected. Live synthetic registration, vs_token login and credential denial passed, with device/credential canaries absent from Docker logs. No original client/device records were used.

The Caddy configuration validates with defensive access-log suppression for misrouted bootstrap/account paths. These checks do not establish formal anonymity or long-duration production coverage. Collection remains opt-in, and operator disclosure, retention/backups and infrastructure logging responsibilities are documented in device-analytics.md.

## Real Discord OAuth inside BlueStacks — 2026-12-16

The separate installed `com.vshower.prd_sr.pvaccountlab` client loaded the temporary Azure HTTPS login site in its embedded WebView (Chrome 103). The user completed real Discord authentication and consent, then selected Return to game. The native WebView closed and the client submitted `/v2/account/Login` through the real shared-key transport. The private observer recorded only credential-field presence and provider type 0; PVID/vs_token were both present. No credential values were logged by that observer.

This run deliberately stopped at native handoff: the observer returned code 3 instead of forwarding credentials to the live account service. The adapter recorded an authenticated request and protected response; the client displayed Session has expired / Error 2005 PV_ACCOUNT_INVALID_ACCOUNT. That screen is the controlled rejection, not evidence that Discord issued an invalid token. The run establishes real embedded OAuth and native credential submission; it does not establish live backend credential acceptance, OTP issuance or gameplay. Exact credential equality was not asserted by the presence-only observer.

Private evidence: `.tools/discord-live/native_lab.py`, `run-e7tw249p/events.jsonl`, and the adapter log. The lab uses loopback services and test-owned ADB reverse mappings. The original game installation and recovered account data were not modified. The temporary Azure site remains a separate paid test deployment; full native backend acceptance requires connecting its account service and admitting a test world.

## Live PV acceptance of embedded Discord credentials — 2026-12-16

Completed the follow-up with the same disposable BlueStacks account-test client and real Discord identity. A pinned SSH tunnel connected the local fixture to the isolated Azure PV native listener; a loopback-only Go proxy negotiated the required hybrid mTLS with the existing test adapter identity. No decoded account endpoint was exposed publicly. A temporary registry world (ID 1) was admitted after two successful mTLS health checks against the test account service readiness endpoint. This is an account-test readiness substitute, not a functioning game world's health test.

The observer forwarded the native Login form to the actual deployed PV service, mapping fixture world ID 30 to test registry ID 1. PV returned `result_code:1`; returned PVID matched the submitted PVID and a nonempty OTP was issued. The real transport adapter returned a protected success response, and the native client advanced to data loading. A synthetic invalid-credential control against the same private route returned code 3. Observer evidence contains only success/presence/equality booleans, provider 0 and route names, without credential values.

After backend validation the fixture rewrote only game-routing/resource fields (server URL to loopback, selected ID back to 30, resource version to 0 and removal of the CDN entry), keeping all subsequent activity inside the non-gameplay fixture. The latest observed follow-up was `/pv_tracker/MarkAP`, deliberately answered with authenticated code 3. The screen remained at Downloading data: 99%. That position is outside the completed OAuth/account acceptance boundary; the precise loading dependency was not traced. No game backend, resource update or gameplay success is asserted, and OTP validation by a game service was not exercised.

Private evidence: `.tools/discord-live/run-syw5mtv_/events.jsonl`, adapter log, `native_lab.py` and `native-proxy.go`. This supersedes the previous run's remaining live credential acceptance/OTP-issuance gap, while retaining its controlled-stop evidence. The temporary Azure deployment remains running for further user-directed testing.

## Temporary OAuth apparatus closeout — 2026-12-16

At the user's request, stopped the loopback native fixture and its child account/transport/session processes, private hybrid-mTLS proxy and pinned SSH forwarding session. Verified no test listeners remained on ports 8080, 18081–18083, 18443, 19090–19091 and 19094–19096. BlueStacks was already closed; ADB reconnect cleared its offline transport and no devices remained, so the test reverse mappings no longer had a live transport. No original game data was cleared.

Removed the isolated `pv-discord-live` Docker containers, network and disposable data volume. Retained ignored local evidence/tooling and the separately configured Discord application. Requested deletion of the dedicated Azure resource group `blustone-pv-oauth-test-20261216`, including test account databases, VM, disk and networking. The retired Azure callback must be removed from the Discord application's allowed Redirects before the public DNS name can be reused by another tenant. Do not reuse the retired deployment URLs.
Azure resource group absence was subsequently confirmed with `az group exists` returning false; teardown completed.

## Shared bright account palette — 2026-12-16

Updated the shared account stylesheet and browser theme colors for login, completion, export and support, including localized and legacy entry documents. My Info retains its specialized light accents. Rendered all five account page types in all five languages at 390px and 1280px (50 static renders, JavaScript disabled): HTTP 200, light native-control scheme and no horizontal overflow. Visually inspected phone login and desktop completion screenshots. This styling-only check does not repeat OAuth acceptance. Private screenshots and results: `.tools/web-preview/bright-*`.

## Player-facing account-site branding — 2026-12-16

Removed Platform-V/PV labels from static player-facing text in all five locales and legacy entry documents, preserving account-versus-game-data scope explanations. Replaced the diamond header/favicon references with the supplied original 512px Blustone app icon and recorded artwork provenance separately from software licensing. Verified 50 desktop/mobile localized renders, header labels, successful icon decoding at its original dimensions, light color scheme and no horizontal overflow. Visually inspected the phone login header. Private evidence: `.tools/web-preview/branding-*`.

## Nickname confirmation and trusted assignment — 2026-12-16

Implemented native ConfirmNickname with current PVID/OTP verification, one-envelope responses, Unicode NFC/full case-folded atomic uniqueness, combined recovered/Google substring filtering, and mandatory exact reservations. The default reserved seed contains 597 character/name aliases, selected localized locations and game/owner names, with operator additions. Per-account confirmation replaces the global config flag; historical names are reserved without silently confirming or renaming them. Normalized legacy collisions abort transactional migration. Native retries of the same committed name return the stored spelling, including a previously approved Natara name; they still require current OTP and mandatory format/reservation checks.

Natara has an availability operation and a trusted own-account assignment operation requiring both manage and nickname_approve scopes plus approval provenance. It bypasses both bad-word sources but cannot bypass reserved names or uniqueness. The legacy display-name route uses the same authority with ordinary content filtering and rejects reset-to-Discord. Game validation, native Login and My Info use the selected account nickname rather than Discord metadata. No LLM provider call is made by PV.

Full Go tests and vet passed in PV and Transport. New tests cover canonical/case-fold collisions, concurrent claims, persistence, migration rollback, current/rotated OTP handling, per-account native login flags, mandatory reserved names under trusted approval, normal-route bypass rejection, scope denial, command replay and Discord-name stability. Linux Docker race tests passed for nickname policy/storage/native HTTP/player packages. The service Docker image built with dictionary/license notices and passed real loopback HTTP registration, filtering, confirmation, case-insensitive duplicate rejection, login confirmation and stale-OTP checks using disposable synthetic accounts. Test container/data were removed. The final same-name Natara retry case is covered by the player suite; no cloud or BlueStacks apparatus was recreated.

The native request and success callback were checked against the copied verified source: ConfirmNickname sends PVID/OTP/nick_name and on success reads ret_data.nick_name and sets its confirmation flag. Native UI acceptance of the newly implemented handler remains a future client test. The endpoint guide, Natara OpenAPI contract, scope/configuration and migration instructions are in nicknames.md.

## Native portrait dimensions — 2026-12-25

Build 28010 checks for a width and height of exactly 100 before attaching a portrait. The stock Android client reproduced an empty frame on the Expedition Area and player card with 96×96, 128×128 and 256×256 PNGs. Shortening the filename and reducing a 256×256 PNG to about 3 KB still left the frame blank. Both the shared default and the 100×100 PNG returned by PV displayed on both screens. The tests used an isolated guest and a local world.

Check image dimensions as well as HTTP delivery. A successful download or a working My Info page alone cannot establish native compatibility. The regression test checks the PNG returned by the photo handler and verifies that repeating a sync with the same hash keeps its URL.

## Shared default and Discord profile photos — 2026-12-16

Bundled the operator-identified recovered blue person avatar unchanged (SHA-256 915a3178fa036c7859a39d6bb3b98a806c3aab6786919efc3bcc8f6243dca1e0). The service embeds it read-only and the static site includes the same bytes at profiles/default-v1.png. It is outside PROFILE_DIR and is never owned by a player record. Native guest registration/login, My Info, exports and private credential validation return a shared fallback URL rather than an empty photo URL. Guest-only native deployments derive the absolute URL from the configured public/discovery origin or DEFAULT_PROFILE_URL.

Initial Discord creation/linking copies a custom avatar or the user's own Discord default avatar. Later updates remain explicit Natara requests. Actual changes publish a new opaque local URL. Fetch failure preserves an existing copy; an unavailable initial/missing copy renders the shared fallback. The public shared asset is served without account/database access, and Caddy serves it independently of the browser proxy. The existing phone recovery files were read only.

Full Go tests and vet pass. Lifecycle tests verify guest and future-account fallback, Discord custom/default copies, cache-changing URLs, failed refresh retention, missing-file repair, and the exact shared-image checksum after photo changes, owner deletion and cleanup. Static/embedded bytes agree; GET, HEAD and conditional caching are covered. Linux Docker race tests passed for avatar/player/native HTTP/runtime packages. Caddy GET/HEAD served the 996-byte original with the browser backend deliberately unavailable. The rebuilt Docker service's synthetic guest registration/login returned the shared URL and fetched the correct image through Caddy. Disposable service containers and the temporary Caddy process were stopped. No cloud or BlueStacks testing apparatus was recreated.

Closeout: full Go tests and go vet passed in PV and Transport. Export regression verifies structured nickname provenance and credential exclusions through the shared browser export builder. Nickname reuse is approved; Transport defaults reject the unused push-token route.

Maintenance closeout: root and nested-prefix checks passed for all eleven maintenance pages, including language links, CSS, timer and all four frames. The previous source-reassignment animation was observed making repeated cancelled image requests after its initial cached frames were discarded. The corrected persistent-layer implementation passed cache eviction/garbage collection with the image origin unavailable, motion-preference changes and a 90-second live static-page check. The deployed check recorded four initial frame loads and no failed/cancelled requests. These static browser checks do not validate account or gameplay flows.

Production startup closeout: registry configuration accepts its implemented nickname_approve scope, and registry mode can start with an empty directory while static-only routing still requires configured rows. The dedicated platformv-health command checks backend readiness through scoped hybrid mTLS. Deployment-specific material and the custom production art remain outside the public application repository.

## Maintenance layout on older Android WebViews — 2026-12-17

Stock BlueStacks uses Chrome WebView 103.0.5060.129, which ignores the maintenance page's cqw-based sizes. Added viewport-derived fallback dimensions before the existing modern declarations, plus a stylesheet query version in all 12 maintenance entry pages. Artwork, animation, timer and localization content remain unchanged. The compatibility regression checks five languages at three viewport sizes with modern and older-parser-compatible CSS, verifies equivalent geometry and rejects overlapping alert/message/timer regions. Existing root/release-prefix maintenance resource, navigation and four-frame animation checks passed.

The static production update was deployed separately without changing backend code or Front Door routing. The operator confirmed correct rendering on both Samsung Galaxy and stock BlueStacks before approving this commit.

## Cross-project Chat erasure acceptance — December 22, 2026

The [local integration report](chat-erasure-acceptance.md) records successful real
private mTLS/Go-bridge delivery to the new Chat worker, partial cleanup followed
by restart/redelivery, completion acknowledgement, audience isolation and
preservation of other users/newer activity. This used synthetic temporary state;
no production rollout, provider calls or full-stack restore was performed.

## Removed unused internal routes

Removed DELETE `/internal/natara/v1/servers/{id}`, PUT
`/internal/natara/v1/players/me/display-name`, and GET
`/internal/natara/v1/players/me/requests`. Earlier compatibility-route references
above describe historical checkpoints. Server disabling/re-enabling still uses
PUT `/servers/{id}/disabled`, and reviewed nickname assignment still uses PUT
`/players/me/nickname`. Request creation and owner-scoped individual status/export
retrieval remain available. Regression tests verify retired calls return 404
without changing data, while retained routes and ownership checks still work.


## Readable signed export correction

New signed exports expose their payload as an ordinary JSON object, with the existing Ed25519 signature authenticating normalized content and protected metadata. This supersedes the earlier encoded-payload format and exact-whitespace extraction claim. Historical encoded packages still verify. Tests cover readable large integers, payload/metadata/signature tampering, indentation, legacy verification, CLI extraction, ownership, rotation and deletion. No deployment or Chat source modification was performed.


## Signed normal export only

The normal owner-scoped export endpoint now returns the stored signed readable package; the separate signed-export route returns 404. New Natara and browser exports require a signing key and never fall back to unsigned content. Historical unsigned snapshots return 409 export_signature_unavailable, and legacy unsigned browser tickets return 410. Stored signatures survive rotation unchanged. Tests cover missing-key failure without persistence, normal-route verification/ownership, removed-route 404, historical snapshots, browser redemption, rotation and deletion. Chat must switch its download path to /export. No deployment or Chat source change was made.


## Natara policy page links

Added private GET policies/terms and policies/privacy using the existing discovery configuration and locale substitution. Registry middleware requires a verified manage/catalog mTLS identity before delegation; no Discord actor or player linkage is needed. Tests cover both policies, supported/native locales and fallback, maintenance, live configuration changes, custom URLs, unauthorized/unverified certificates, methods and malformed/duplicate/unknown queries, missing configuration and credential-formatted policy entries. No page fetch, policy publication or deployment is performed.


## Natara account sign-in page link

Added GET account/login-url alongside the private policy-link reads. It resolves email_login.address from the same reloadable discovery file, localizes it and omits native-only param_format. Extended tests cover both permitted mTLS scopes, missing/unverified/unauthorized identities, languages/fallback, maintenance, custom URL reloads, method/query rejection, missing/nil/unreadable configuration and missing email_login without a hardcoded fallback. No OAuth state/session is created and no Chat or deployment change is made.


## Split login and My Info origins

Added optional LOGIN_PUBLIC_URL, host-bound browser sessions, a one-use 60-second return to the original guest browser and preserved native link completion. Tests cover standalone sign-in on the login origin, host-only cookies, guest PVID preservation, wrong-browser handoff rejection, replay rejection and cross-origin cookie replay. Existing single-origin tests remain applicable.
