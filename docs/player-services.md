# PV player services and Natara integration

This unreleased v1 iteration implements Discord-created/linked accounts, player self-service, freeze policy, copied Discord profile photos and an outbound request outbox. Real Discord and SMTP-provider acceptance tests require operator credentials. The earlier [native web-login simulation](web-login-simulation.md) establishes the client handoff; it does not establish Discord's browser/MFA compatibility.

## Enable in Docker

Use `compose.yaml`, `compose.natara.yaml`, and `compose.players.yaml` together. The existing Natara registry bootstrap, service certificates and health-probe policies still apply. Keep one PV process per account/registry database. The default adapters remain SQLite and a persistent Docker volume for image files.

Create private files `.secrets/discord-client-secret` and `.secrets/smtp-password`. The latter may be empty with mail disabled. Configure these operator values in the environment or ignored `.env`:

```dotenv
PV_OWNER_DISCORD_IDS=YOUR_DISCORD_USER_ID
PLAYER_PUBLIC_URL=https://accounts.example.org
SUPPORT_CONTACT=mailto:your-support-address@example.org
DISCORD_CLIENT_ID=YOUR_APPLICATION_ID
# Optional outbound SMTP (leave SMTP_HOST empty to disable):
SMTP_HOST=smtp.gmail.com
SMTP_PORT=587
SMTP_TLS_MODE=starttls
SMTP_USERNAME=your-account@gmail.com
SMTP_FROM=your-account@gmail.com
SMTP_REPLY_TO=your-account@gmail.com
```

```powershell
docker compose -f compose.yaml -f compose.natara.yaml -f compose.players.yaml up -d --build
```

Publish only the web/image listener `accounts:8092` through your HTTPS reverse proxy/CDN. It speaks ordinary HTTP inside the infrastructure network; the external origin must use HTTPS. Keep `8090` (decoded account backend) and `8091` (Natara mTLS management) private. Public web traffic does not use the legacy encrypted transport; the native account APIs still do. Apply infrastructure request limits to public OAuth starts and images, and do not log OAuth query strings, cookies, callback response bodies or credentials. Public endpoints are `/oauth/discord/start`, `/oauth/discord/callback`, `/web/account`, `/profiles/<opaque-version>.png`, and `/support`.

The configured support contact is published at `/support`; it is also returned to Natara in the player summary. This is the point of contact for guest/lost-access requests that cannot use linked self-service. A device ID is not accepted as ownership proof. Natara should give players this link, and operators should publish it in their privacy/support information.

### Configuration

| Setting | Meaning |
| --- | --- |
| `PLAYER_FEATURES` | `true` enables this optional iteration; requires Natara registry configuration. |
| `PLAYER_PUBLIC_URL` | HTTPS origin, no path/query/credentials; used in callbacks and image URLs. |
| `PUBLIC_LISTEN_ADDR` | Internal web/image listener, default `:8092`. |
| `SUPPORT_CONTACT` | Required `mailto:` or HTTPS contact. |
| `DISCORD_CLIENT_ID` | Canonical Discord application ID. |
| `DISCORD_CLIENT_SECRET_FILE` | File holding OAuth client secret; separate from bot token. |
| `DISCORD_REDIRECT_URI` | Defaults to the public origin plus `/oauth/discord/callback`; must match that route exactly. |
| `PROFILE_DIR` | Persistent image directory; defaults to `profiles` next to the account database. |
| `PLAYER_REQUEST_RETENTION` | Request/progress/export retention, default `720h`, minimum `1h`. |
| `SMTP_HOST` | Empty disables sending; requests remain Pending. |
| `SMTP_PORT` | Default `587`. |
| `SMTP_TLS_MODE` | `starttls` (mandatory TLS upgrade) or `implicit` (usually 465); no plaintext fallback. |
| `SMTP_USERNAME`, `SMTP_PASSWORD_FILE` | Provider credentials, supporting PLAIN or LOGIN over verified TLS. |
| `SMTP_FROM`, `SMTP_REPLY_TO` | Bare email addresses; From required when mail enabled. |
| `SMTP_NO_AUTH` | Explicit `true` for a trusted relay; TLS remains mandatory. Not enabled by the sample Compose file. |
| `SMTP_MAX_ATTEMPTS` | Default 8, range 1–20, with bounded exponential backoff. |

**Email-service option:** any compatible authenticated SMTP provider can be configured. Complete its sender/domain verification and use its host, port and credentials. No particular commercial service, Azure account or Exchange subscription is required.

**Personal Gmail option:** use `smtp.gmail.com:587`, STARTTLS, your full Gmail address for username/From, and a Google App Password in the secret file. Enable Google 2-Step Verification first. Some security configurations do not offer App Passwords. Normal Google account passwords are not supported for this setup. Personal Gmail has sending/anti-abuse limits, currently up to 500 messages/day. Google revokes App Passwords when the account password changes. See [Google App Passwords](https://support.google.com/accounts/answer/185833) and [Gmail SMTP](https://developers.google.com/workspace/gmail/imap/imap-smtp).

Authenticated submission on 587 is not subject to Azure's general outbound port 25 block. Provider delivery policies and your firewall still apply. ACS SMTP can also be configured where available; see the retirement note in [planning](player-self-service-plan.md). Provider credentials and OAuth credentials have not been integration-tested against real accounts in this iteration.

## Discord creation, login and guest linking

Register an application following [Discord setup](discord-app-setup.md). PV uses authorization code + S256 PKCE and `identify`, an expiring SQLite-backed attempt, a Secure/HttpOnly/SameSite=Lax browser cookie and one-use state. Code exchange and Discord identity lookup occur on PV. A public claimed Discord ID never creates a trusted link. Discord tokens are used for verification and are not returned to the game or stored as persistent account credentials.

For new installations, discovery must advertise `sns_list: [0]` and an `email_login` record:

```json
{"url_key":"email_login","address":"https://accounts.example.org/oauth/discord/start","param_format":"?app_code=%s&market=%d&lang=%s"}
```

Discovery is a separate service and is not added here. The client still labels this entry **Email Sign In**. On verified Discord completion, PV atomically creates or resolves the linked PVID and returns a native bridge completion. The subsequent encrypted `/v2/account/Login` performs ordinary credential validation and OTP rotation. Frozen accounts cannot complete login. Account creation is linked directly; a guest need not be created first.

For an existing guest, the existing authenticated `/pv_account/get_token` logical backend validates PVID/OTP and issues a one-use, ten-minute linking ticket. Login responses supply a `my_info` URL record for `/web/account` with `?web_token=%s&sns=%s&lang=%s`. Opening that path consumes the ticket and starts Discord authorization. The ticket is bound to the guest's credential epoch; freeze/revocation makes it unusable. Linking keeps the guest PVID/history and rotates its vs_token once, invalidating its old OTP. A Discord identity cannot link to a second PVID and a PVID cannot link to a second Discord identity. Account merging/unlinking is not implemented.

The native **guest linking through My Info** path still needs a full client test: server-side ownership/ticket/link behavior is covered, but the My Info callback/UI can differ from the tested title-screen Email Sign In callback. No manual collection of guest credentials in Discord messages is provided. If that UI path needs adaptation, operators must not substitute an unverified Discord-ID/PVID binding.

`/pv_account/get_token` must route to this PV backend in transport (the standard account group can provide it); do not turn on replay caching for this short-lived capability. No change to the released transport repository is required by this code. Existing discovery configuration must point account routes at this backend.

## Natara player API

All paths below begin `/internal/natara/v1/players/` on the existing private listener. Require an exact mTLS identity with `manage` scope and a single canonical `X-Discord-User-ID` derived from the actual Discord interaction. A linked player needs **no administrative role** for their own operations. Never display credentials in bot messages.

Player mutations do **not** use registry `If-Match`: they have account-specific transactional semantics. POST revoke/request, PUT freeze and PUT external outcomes require an `Idempotency-Key` (1–128 ASCII letters/digits/hyphen/underscore). Receipts last seven days, compare exact method/path/body and actor, and return `Idempotency-Replayed: true` on retry. Do not retry with a new key after an uncertain outcome. Freeze/outcome retries recheck current administrative permissions.

| Method | Suffix | Actor/body |
| --- | --- | --- |
| GET | `me` | Linked player summary: PVID, Discord ID, profile URL, effective freeze, resume time, support contact. |
| PUT | `me/display-name` | Linked player, `{"display_name":"Chosen name"}` or `{"display_name":null}` to reset to Discord. Requires Idempotency-Key. |
| POST | `me/revoke` | Linked player, `{}`. Revokes vs_token and OTP; next Discord login supplies a new vs_token. |
| POST | `me/requests` | Linked player, `{"kind":"export"}` or `{"kind":"deletion","confirm_pvid":123}`. Deletion must confirm the same player's PVID. |
| GET | `me/requests` | All retained requests belonging to this Discord actor, even after account deletion. |
| GET | `me/requests/{request_id}` | One owned request's PV/external progress. |
| GET | `me/requests/{request_id}/export` | Owned PV export as JSON, including base64 PNG when present; never credentials. Download is mTLS-only for Natara to deliver privately. |
| PUT | `me/photo` | Linked player, `{"avatar_hash":"<fresh global Discord avatar hash>"}`. An explicit empty string clears to the client's default. Uses natural PUT refresh semantics, not durable command receipts. |
| PUT | `{pvid}/freeze` | PV Owner only, `{"frozen":true,"resume_at":null}` or future RFC3339 timestamp; `{"frozen":false,"resume_at":null}` clears. |
| PUT | `requests/{request_id}/servers/{server_id}` | Current Server Owner for that server, or PV Owner. Body `{"status":"reported_completed"}` or `{"status":"unconfirmed"}`; this is an assertion, not automatic verification. |

Successful responses use `{"data":...}` without a registry revision. An unlinked summary is 404. Wrong certificate/role is 403; malformed request is 400/415/422, idempotency conflict 409, missing record 404. Keep the request ID from a creation response and poll progress; the creation receipt may show Pending even after cleanup or delivery completes.

Example request summary:

```json
{"data":{"id":"opaque-request-id","pvid":123,"kind":"deletion","created_at":"2026-12-13T00:00:00Z","pv_status":"completed","external":[{"server_id":4,"status":"submitted"}]}}
```

Show external **Submitted**, without describing the delivery mechanism. External statuses are `pending`, `submitted`, `failed`, `reported_completed`, `unconfirmed`. Only PV's own work uses `pv_status`; an external assertion never changes it into a claim of universal completion. Natara must implement its own interaction confirmations, polling and private file delivery; this PV code sends no Discord messages.

## Freeze, revocation and server access

A freeze keeps vs_token, invalidates OTP and blocks subsequent credential checks/logins. A resume time automatically permits fresh login after that instant, without reviving OTP. Explicit unfreeze also leaves old OTP invalid. Freeze/revocation increments a credential epoch so a login started before that change cannot overwrite it. Games must consult the account authority when validating PVID/OTP; PV cannot stop an independently implemented game that continues trusting old cached credentials. The game-facing validation endpoint below enforces this rule and returns display metadata.

Server selection is written with successful guest registration/login in the same account transaction. It stores PVID/server/first-last selection, not device ID. Guest history survives Discord linking. This is account-authorized selection history, not proof of game entry. Pre-migration accounts without complete recorded coverage conservatively include retained registry records overlapping their possible lifetime. A missing external contact leaves that server Pending for manual coordination.

Servers now use **Disabled**, with `PUT /servers/{id}/disabled {"disabled":true|false}` on the registry API. DELETE remains a compatibility alias for disabling. Disabled entries remain visible to authorized managers, are omitted from discovery/admission, and retain IDs, resource reservations, contact history and ownership information. Re-enabling keeps the ID and resets health to Unknown. Explicit preferred/fallback references must be changed before disabling. Older `deleted:true` records migrate to Disabled; old retry receipts can retain their earlier schema.

Server registration requires `owner_email`, a bare request-handling address; authorized owners/PV can update it. Existing records can be disabled/re-enabled without this field, but an owner-field update requires a valid contact. Email ownership verification is not implemented; Natara and the PV Owner should verify the operational contact during server onboarding. This address/history is never in the public catalog or player-facing request progress. Transfer preserves the existing contact until an authorized update; review it when transferring ownership.

## Photos and retention

PV copies the global Discord avatar at initial creation/linking, then only on explicit Natara refresh. Ordinary login does not silently import later changes. The downloader requests a 256px static PNG, bounds input bytes/dimensions and re-encodes it; this is an implementation default, not a recovered native size requirement. The original Discord image can be animated, but the game copy is static. Every actual refresh publishes a new opaque filename/URL, retaining the prior copy on failure. Concurrent refresh conflicts require retry instead of overwriting another completed refresh. No arbitrary URL fetch or upload website is exposed.

The client caches images; accumulation is an accepted assumption. PV's older unreferenced files are cleaned hourly. Deletion removes credentials/link/history immediately and makes the URL unavailable at origin; completion is recorded after file cleanup. Previously generated PV export contents are also removed on deletion. Request/progress records, limited external notification data and administrative retry receipts remain for their configured handling period; PVID reservations remain permanently. This is operational deletion behavior, not a claim of legal compliance or forensic erasure. Operator backups, logs, Discord-delivered exports, infrastructure CDN caches and external servers have their own retention responsibilities. Public image cache lifetime is one hour unless infrastructure overrides it.

Exports include PV-owned identity/profile information, current owned server records (including Disabled records), and observed server history, excluding vs_token, OTP, provider tokens and keys. This is a PV data export, not a merged game export. The mail outbox contains only correlation/PVID/server/request type, never credentials or image/export attachments. Relay acceptance means Submitted, not Delivered. A crash between SMTP acceptance and committing progress can duplicate a notification with the same Message-ID. Bounded retries and per-request progress make this visible; there is no claim of exactly-once email.

The mail worker checks once per minute. Retention/photo cleanup runs hourly. Logs use structured stdout events for service startup, account requests, Natara player requests and worker failures; secret values and request bodies are not logged. Use Docker log rotation from the base Compose file. Set proxy logging accordingly; application logging cannot redact an independent CDN's logs.


## Owned server records in export and deletion

Exports include `owned_servers`, containing the requester's current registry records and their configuration/contact history. Disabled owned records are included. Owned server IDs also participate in external request coordination even when no game login was recorded there.

Deletion anonymizes owned operational records rather than deleting their rows. The ID and resource-version reservation remain; owner Discord ID, contact/email history, localized text and URLs are removed. The server becomes `disabled: true, erased: true`. Erased reservations cannot be re-enabled or reassigned as normal server configurations. References in preferred/fallback/order settings are removed; the PV Owner may need to choose a new preference. Identifying entries in other servers' contact history and cached administrative mutation replies are also removed. Shared resource locations still used by another owner's row remain operational.

The request is durable across the account and registry stores. Account credentials/linkage are removed first, registry erasure is retried idempotently, and `pv_status` remains Pending until registry and file cleanup finish. Pending owners' worlds are hidden from catalog/admission while cleanup is incomplete. Pending deletion work is retried by the minute worker and is not silently aged out by ordinary request retention. Deleting the last PV Owner requires transferring/elevating another PV Owner first, preventing an ownerless platform.

Service/server audit logs are not erased with operational rows: they follow the applicable retention policy. Docker service-log rotation remains configured in Compose; registry audit-log retention is operator-managed. Backups, retained case records and external logs retain their documented boundaries. Preserving an ID does not claim that every retained log has been anonymized.

## Display name and game credential validation

On verified Discord login, PV records `global_name`, falling back to `username`. The default effective display name follows the latest name observed at Discord login. A player may set a Natara override (1–64 Unicode codepoints, nonblank, no control characters); subsequent logins retain that override. Resetting with explicit null returns to the most recently observed Discord name. The chosen name, source name and override are included in the PV export. This identity is separate from a game's own character nickname.

Game services use **POST `/internal/accounts/v1/validate`** on the private `8091` listener. Provision each trusted game service its own client certificate and give its exact URI SAN the `validate` scope in `NATARA_IDENTITIES_FILE`, for example:

```json
{
  "spiffe://blustone.local/natara": ["manage", "catalog"],
  "spiffe://blustone.local/discovery": ["catalog"],
  "spiffe://blustone.local/game/classic": ["validate"]
}
```

The same required hybrid TLS policy applies. `manage` or `catalog` alone does not permit credential validation; `validate` does not permit management. No game validation identities are granted by the default configuration. This endpoint is not public and must not be added to the public transport route table. The reference `natara-client` CLI also accepts this exact validation path with a game certificate, without an actor or registry revision.

Request:

```json
{"pvid":123456789,"otp":"<current account OTP>"}
```

Successful HTTP 200 response:

```json
{"valid":true,"pvid":123456789,"display_name":"Chosen display name","profile_url":"https://accounts.example.org/profiles/opaque-version.png"}
```

Wrong/expired/revoked/frozen/deleted credentials return HTTP 401 `{"valid":false}`, without identity metadata. Unauthorized certificates return 403; malformed JSON 400; unavailable authority 503. A game must fail closed on unavailable validation and must not continue using an indefinitely cached successful check. Responses use `Cache-Control: no-store`. Guests return their PV nickname and an empty photo URL; linked players return their current effective name/photo. Discord IDs, vs_token and provider tokens are never included.

## Partner notification templates

Outbound notifications are multipart/alternative HTML plus plain text, using embedded templates in `internal/player/templates`. They identify the player by **PVID**, with server ID and a stable request reference. They contain no Discord profile identity or credentials. Export requests ask for secure transfer; deletion requests specify identifiable-field erasure while preserving IDs. Both explain that logs follow their retention policy. The contact is SMTP Reply-To when set, otherwise From.

Preview the synthetic [export notice](email-examples/export.html) and [deletion notice](email-examples/deletion.html). The plain-text alternatives are beside them. SMTP acceptance still reports only Submitted to the player, without exposing the delivery mechanism or claiming partner completion.

Registry anonymization does not shut down externally hosted game processes or revoke infrastructure-issued certificates. Operators must separately withdraw any partner access that should end; the default validation allowlist grants no game identity automatically.

For game implementers, see the dedicated [PVID/OTP validation integration guide](game-server-validation.md), including certificate provisioning, failure/retry policy and helper-client response handling.

## Natara notifications

The durable encrypted PV outbox and mTLS claim/ack API are implemented. Natara pulls pending notices; PV never calls Discord. Default undelivered TTL is **five minutes**, configurable through `NOTIFICATION_TTL`. Leases default to 30 seconds and are capped by expiry. Claim and acknowledgement both enforce the deadline.

Notifications require explicit linked-player consent. Implemented producers cover account suspensions, valid-credential maintenance entry denials and opt-in scheduled maintenance reminders. General maintenance should use server announcements, not unsolicited bulk DMs. Full worker integration, Discord pacing and actual sending belong to the separate Natara bot. No Discord messages are sent by PV tests.

See [Natara notification API and worker contract](natara-notifications.md) for deployment, preferences, examples, retries, cancellation and privacy. This is separate from the existing SMTP outbox for partner privacy requests.
