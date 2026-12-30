# PV player services and Natara integration

This unreleased v1 iteration implements Discord-created/linked accounts, player self-service, freeze policy, copied Discord profile photos and distributed account requests. Real Discord acceptance tests require operator credentials. The earlier [native web-login simulation](web-login-simulation.md) establishes the client handoff; it does not establish Discord's browser/MFA compatibility.

## Enable in Docker

Use `compose.yaml`, `compose.natara.yaml`, and `compose.players.yaml` together. The existing Natara registry bootstrap, service certificates and health-probe policies still apply. Keep one PV process per account/registry database. The default adapters remain SQLite and a persistent Docker volume for image files.

Create the private file `.secrets/discord-client-secret`. Configure these operator values in the environment or ignored `.env`:

```dotenv
PV_OWNER_DISCORD_IDS=YOUR_DISCORD_USER_ID
PLAYER_PUBLIC_URL=https://accounts.example.org
SUPPORT_CONTACT=mailto:your-support-address@example.org
DISCORD_CLIENT_ID=YOUR_APPLICATION_ID
```

```powershell
docker compose -f compose.yaml -f compose.natara.yaml -f compose.players.yaml up -d --build
```

Publish only the web/image listener `accounts:8092` through your HTTPS reverse proxy/CDN. It speaks ordinary HTTP inside the infrastructure network; the external origin must use HTTPS. Keep `8090` (decoded account backend) and `8091` (Natara mTLS management) private. Public web traffic does not use the legacy encrypted transport; the native account APIs still do. Apply infrastructure request limits to public OAuth starts and images, and do not log OAuth query strings, cookies, callback response bodies or credentials. Public endpoints are `/oauth/discord/start`, `/oauth/discord/callback`, `/web/account`, `/profiles/<opaque-version>.png`, and `/support`.

The configured support contact is published at `/support`; it is also returned to Natara in the player summary. This is the point of contact for guest/lost-access requests that cannot use linked self-service. A device ID is not accepted as ownership proof. Natara should give players this link, and operators should publish it in their privacy/support information.

### Configuration

Profiles can be hosted independently from account pages. With Azure publication
enabled, PV uploads normalized images before committing their URLs, retains local
copies for exports/backups, and removes unreferenced blobs during photo cleanup.
Failed deletions retain local files for retry. Map `/profiles/<filename>` on the
public image origin to the configured container. Publish the embedded shared
default as `default-v1.png`; per-account cleanup never modifies it. Give the VM
managed identity **Storage Blob Data Contributor** on that container only.
No storage account key is required. Browser APIs and CSRF validation remain on
the browser origin; image embedding does not require shared cookies or API CORS.
Disable caching for user images so cleanup is not defeated by stale copies.

| Setting | Meaning |
| --- | --- |
| `PLAYER_FEATURES` | `true` enables this optional iteration; requires Natara registry configuration. |
| `PLAYER_PUBLIC_URL` | HTTPS browser origin, no path/query/credentials; used in callbacks and browser operations. |
| `PROFILE_PUBLIC_URL` | Optional independent HTTPS image origin. Defaults to `PLAYER_PUBLIC_URL`; applies to all profile URL projections including the shared default. |
| `PROFILE_BLOB_CONTAINER_URL` | Optional Azure Blob container URL, such as `https://storageaccount.blob.core.windows.net/profiles`. Enables managed-identity publication; requires `PROFILE_PUBLIC_URL`. |
| `PUBLIC_LISTEN_ADDR` | Internal web/image listener, default `:8092`. |
| `SUPPORT_CONTACT` | Required `mailto:` or HTTPS contact. |
| `DISCORD_CLIENT_ID` | Canonical Discord application ID. |
| `DISCORD_CLIENT_SECRET_FILE` | File holding OAuth client secret; separate from bot token. |
| `DISCORD_REDIRECT_URI` | Defaults to the public origin plus `/oauth/discord/callback`; must match that route exactly. |
| `PROFILE_DIR` | Persistent image directory; defaults to `profiles` next to the account database. |
| `PLAYER_REQUEST_RETENTION` | Request/progress/export retention, default `720h`, minimum `1h`. |

## Discord creation, login and guest linking

### Static login and My Info pages

The portable static frontend is implemented in `web/site`, with an optional Caddy container. See [web hosting and browser API](web-hosting.md) for same-origin routing, Docker deployment, CDN hosting and maintenance configuration. PV serves browser APIs/redirects rather than account HTML.

The Discord sign-in landing page explains the native **Email Sign In** label and offers **Continue with Discord**. My Info displays the authenticated name, profile picture and account statistics, offers guest-to-Discord linking, PV-only export, and explicitly confirmed deletion. `/web/account` validates the native launch, establishes a ten-minute browser session and redirects to `/{locale}/account.html` without credentials in the URL.

`/v2/account/BindSNS` and `/account/Unbind` remain intentionally unimplemented and omitted from transport's bundled account group. Guest linking uses the authenticated hosted OAuth flow instead. Remove any explicit custom copies of those routes from existing deployments too.

Register an application following [Discord setup](discord-app-setup.md). PV uses authorization code + S256 PKCE and `identify`, an expiring SQLite-backed attempt, a Secure/HttpOnly/SameSite=Lax browser cookie and one-use state. Code exchange and Discord identity lookup occur on PV. A public claimed Discord ID never creates a trusted link. Discord tokens are used for verification and are not returned to the game or stored as persistent account credentials.

For new installations, discovery must advertise `sns_list: [0]` and an `email_login` record:

```json
{"url_key":"email_login","address":"https://accounts.example.org/{locale}/login.html","param_format":"?app_code=%s&market=%d&lang=%s"}
```

PV discovery advertises the configured web entry. The client still labels this entry **Email Sign In**. On verified Discord completion, PV atomically creates or resolves the linked PVID and returns a native bridge completion. The subsequent encrypted `/v2/account/Login` performs ordinary credential validation and OTP rotation. Frozen accounts cannot complete login. Account creation is linked directly; a guest need not be created first.

For My Info, `/pv_account/get_token` validates PVID/OTP. With [Transport browser sessions](web-hosting.md#transport-browser-sessions), PV also requires the current login family. Login responses supply a `my_info` URL record for `/web/account` with `?web_token=%s&sns=%s&lang=%s`. Opening that path opens the static My Info page. Its explicit Link to Discord action starts authorization. The ticket is bound to the guest's credential epoch; freeze/revocation makes it unusable. Linking preserves the PVID, history, guest vs_token and active OTP. The first subsequent Discord sign-in or explicit device revocation replaces the guest credential and invalidates existing game sessions. A Discord identity cannot link to a second PVID and a PVID cannot link to a second Discord identity. Account merging/unlinking is not implemented.

The native **guest linking through My Info** path still needs a full client test: server-side ownership/ticket/link behavior is covered, but the My Info callback/UI can differ from the tested title-screen Email Sign In callback. No manual collection of guest credentials in Discord messages is provided. If that UI path needs adaptation, operators must not substitute an unverified Discord-ID/PVID binding.

`/pv_account/get_token` must route to this PV backend in transport (the standard account group can provide it); do not turn on replay caching for this short-lived capability. No change to the released transport repository is required by this code. Existing discovery configuration must point account routes at this backend.

## Natara player API

All paths below begin `/internal/natara/v1/players/` on the existing private listener. Require an exact mTLS identity with `manage` scope and a single canonical `X-Discord-User-ID` derived from the actual Discord interaction. A linked player needs **no administrative role** for their own operations. Never display credentials in bot messages.

Player mutations do **not** use registry `If-Match`: they have account-specific transactional semantics. POST revoke/request, PUT freeze require an `Idempotency-Key` (1–128 ASCII letters/digits/hyphen/underscore). Receipts last seven days, compare exact method/path/body and actor, and return `Idempotency-Replayed: true` on retry. Do not retry with a new key after an uncertain outcome. Freeze retries recheck current administrative permissions.

| Method | Suffix | Actor/body |
| --- | --- | --- |
| GET | `me` | Linked player summary: PVID, Discord ID, profile URL, effective freeze, resume time, support contact. |
| POST | `me/nickname/availability` | Check normal filters and availability; this does not reserve the name. |
| PUT | `me/nickname` | Assign a Natara-approved name; also requires `nickname_approve` certificate scope and approval metadata. Mandatory reserved names and uniqueness still apply. |
| POST | `me/revoke` | Linked player, `{}`. Revokes vs_token and OTP; next Discord login supplies a new vs_token. |
| POST | `me/cancel-deletion` | Send `{}` as the linked Discord user before the deadline. Use a new idempotency key for each confirmation. |
| POST | `me/requests` | Linked player, `{"kind":"export"}` or `{"kind":"deletion","confirm_pvid":123}`. Deletion must confirm the same player's PVID. |
| GET | `me/requests/{request_id}` | One owned request's PV progress. |
| GET | `me/requests/{request_id}/export` | Owned ZIP through the [JSON bridge](signed-exports.md). Download is mTLS-only for Natara to deliver privately. |
| PUT | `me/photo` | Linked player, `{"avatar_hash":"<fresh global Discord avatar hash>"}`. An explicit empty string copies the player's default Discord avatar. Uses natural PUT refresh semantics, not durable command receipts. |
| PUT | `{pvid}/freeze` | PV Owner only, `{"frozen":true,"resume_at":null}` or future RFC3339 timestamp; `{"frozen":false,"resume_at":null}` clears. |

Successful responses use `{"data":...}` without a registry revision. An unlinked summary is 404. Wrong certificate/role is 403; malformed request is 400/415/422, idempotency conflict 409, missing record 404. Keep the request ID from a creation response and poll progress; the creation receipt may show Pending even after PV cleanup completes.

Example request summary:

```json
{"data":{"id":"opaque-request-id","pvid":123,"kind":"deletion","created_at":"2026-12-13T00:00:00Z","pv_status":"completed","external":[]}}
```

See the independent account workers below for service contributions and erasures. The legacy external field remains empty. Natara handles its own user confirmations, polling and private file delivery; PV sends no Discord messages.

## Freeze, revocation and server access

A freeze keeps vs_token, invalidates OTP and blocks subsequent credential checks/logins. A resume time automatically permits fresh login after that instant, without reviving OTP. Explicit unfreeze also leaves old OTP invalid. Freeze/revocation increments a credential epoch so a login started before that change cannot overwrite it. Games must consult the account authority when validating PVID/OTP; PV cannot stop an independently implemented game that continues trusting old cached credentials. The game-facing validation endpoint below enforces this rule and returns display metadata.

Server selection is written with successful guest registration/login in the same account transaction. It stores PVID/server/first-last selection, not device ID. Guest history survives Discord linking. This is account-authorized selection history, not proof of game entry. Exports mark incomplete historical coverage explicitly; no unobserved game visits or partner requests are inferred.

Servers now use **Disabled**, with `PUT /servers/{id}/disabled {"disabled":true|false}` on the registry API. DELETE remains a compatibility alias for disabling. Disabled entries remain visible to authorized managers, are omitted from discovery/admission, and retain IDs, resource reservations, contact history and ownership information. Re-enabling keeps the ID and resets health to Unknown. Explicit preferred/fallback references must be changed before disabling. Older `deleted:true` records migrate to Disabled; old retry receipts can retain their earlier schema.

Server registration requires no email address. Ownership history stores Discord IDs and change times.

## Photos and retention

Every account receives a photo URL. Unlinked accounts use the recovered blue abstract-person image at `/profiles/default-v1.png`. It is embedded read-only in the service and also included at that exact path in the static site, so it can be hosted by Caddy, Azure Storage or a CDN. Caddy serves it before the browser proxy and does not require the API/database to be available. It is outside `PROFILE_DIR`, never a per-account object, and is never deleted during account deletion, photo refresh or cleanup.

Native guest-only deployments derive its absolute URL from `PLAYER_PUBLIC_URL` or discovery's `pv_url`. When neither is configured, set `DEFAULT_PROFILE_URL` to an absolute HTTPS URL hosting this asset; startup refuses to advertise an empty image URL. The base Compose stack already configures discovery. Infra must route `/profiles/default-v1.png` to the static site/CDN or the public player listener; it is an image, not an encrypted Transport API route.

PV imports a global avatar when a player first creates or links a Discord account. Later changes require **Sync Photo** in Natara. Signing in leaves the player's chosen copy alone. A custom avatar uses one static PNG request with `?size=512`. An empty hash selects the [Discord default avatar](https://docs.discord.com/developers/reference#image-formatting) using `(user_id >> 22) % 6` for migrated usernames or `discriminator % 5` for legacy accounts. Only these Discord endpoints can supply images.

PV normalizes the download to a square 512×512 PNG and derives the 100×100 PNG from that copy. Each file has an independent opaque name. No caller should infer a filename from the other size or from a Discord ID.

| Consumer | Photo selection |
| --- | --- |
| Native login, relationships, private game validation and Natara | `profile_url` stays at exactly 100×100. Build 28010 leaves other dimensions blank. |
| My Info | `GET /web-api/me` returns the 512×512 URL in `profile_url` when available, falling back to the smaller image. |
| Signed export | Available portraits are PNG files in `Platform/Profile/`. |

Existing accounts keep their current 100×100 image until the next explicit sync. The same custom avatar hash skips a download only when both files are present. Sync also repairs a missing copy. The shared guest default remains a separate, read-only 100×100 asset.

Both PNGs are staged in `PROFILE_DIR`. If blob publication is configured, both uploads must succeed before PV switches the account to the new revision. A failed import preserves the previous revision. A concurrent refresh that loses the revision check must retry. Include the entire profile directory in backups. Replacement and account deletion retire both files together. Hourly cleanup removes unreferenced blobs and local files and retries failed deletions.

Clients can cache older URLs. PV's image handler allows an hour for individual photos and a day for the shared default. Infrastructure may override those values. If a local image is missing, the handler returns the shared default until a successful refresh.

Account deletion removes credentials, the Discord link, visit history and previous PV export contents. PV stops serving both URLs and records completion after file cleanup. Request progress and administrative retry receipts follow their configured retention periods. PVID reservations remain permanent. Backups, logs, downloaded or Discord-delivered exports, infrastructure caches and external servers have separate retention policies.

The web export contains PV data only. Natara's combined export includes the same PV snapshot and any contributions received from participating services. The PV snapshot includes current owned servers (including disabled records) and observed server history. It excludes login credentials and keys.

The lifecycle worker consumes delayed account deletion jobs, schedules Natara notifications every 15 seconds, and runs retention/photo cleanup hourly. Logs use structured stdout events for service startup, account requests, Natara player requests and worker failures; secret values and request bodies are not logged. Use Docker log rotation from the base Compose file. Set proxy logging accordingly; application logging cannot redact an independent CDN's logs.


## Owned server records in export and deletion

Exports include `owned_servers`, containing the requester's current registry records and their configuration/ownership history. Disabled owned records are included; no external request coordination is performed.

Deletion anonymizes owned operational records rather than deleting their rows. The ID and resource-version reservation remain; owner Discord ID, ownership history, localized text and URLs are removed. The server becomes `disabled: true, erased: true`. Erased reservations cannot be re-enabled or reassigned as normal server configurations. References in preferred/fallback/order settings are removed; the PV Owner may need to choose a new preference. Identifying entries in other servers' ownership history and cached administrative mutation replies are also removed. Shared resource locations still used by another owner's row remain operational.

The request is durable across the account and registry stores. Account credentials/linkage are removed first, registry erasure is retried idempotently, and `pv_status` remains Pending until registry and file cleanup finish. Pending owners' worlds are hidden from catalog/admission while cleanup is incomplete. Both scheduled and pending deletions survive request retention. Review broker dead letters for failed jobs. Deleting the last PV Owner requires transferring/elevating another PV Owner first, preventing an ownerless platform.

Service/server audit logs are not erased with operational rows: they follow the applicable retention policy. Docker service-log rotation remains configured in Compose; registry audit-log retention is operator-managed. Backups, retained case records and external logs retain their documented boundaries. Preserving an ID does not claim that every retained log has been anonymized.

## Display name and game credential validation

The [nickname API](nicknames.md) and [unique nickname policy](nickname-policy.md) govern the implemented name authority. Accounts use one explicitly selected nickname across native Login, My Info, exports and game credential validation. Discord profile display names may be retained as source metadata but never select or replace that nickname. Legacy display-name overrides are inert metadata; resetting to Discord is rejected. Natara may suggest a Discord name, check availability and assign after its own review. Assignment never calls an LLM from PV.

Game services use **POST `/internal/accounts/v1/resolve-player-context`** on the private `8091` listener. Provision each trusted game service its own client certificate and give its exact URI SAN the `validate` scope in `NATARA_IDENTITIES_FILE`, for example:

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

Wrong/expired/revoked/frozen/deleted credentials return HTTP 401 `{"valid":false}`, without identity metadata. Unauthorized certificates return 403; malformed JSON 400; unavailable authority 503. A game must fail closed on unavailable validation and must not continue using an indefinitely cached successful check. Responses use `Cache-Control: no-store`. Guests return their chosen nickname and the shared recovered default-photo URL; linked players return their chosen nickname and a locally hosted Discord photo. The recovered default remains a fallback while a Discord copy is unavailable. Discord IDs, vs_token and provider tokens are never included.

## Natara notifications

PV publishes consent-gated notifications through the [independent broker](natara-notifications.md).

Notifications require explicit linked-player consent. Implemented producers cover account suspensions, valid-credential maintenance entry denials and opt-in scheduled maintenance reminders. General maintenance should use server announcements, not unsolicited bulk DMs. Full worker integration, Discord pacing and actual sending belong to the separate Natara bot. No Discord messages are sent by PV tests.

See [Natara notification API and worker contract](natara-notifications.md) for deployment, preferences, examples, retries, cancellation and privacy. There is no partner email sender or outbox.


## Export authenticity

### Guest export scope decision (2026-12-14)

The implemented guest export flow provides **PV-held data only**, authorized through the running client's authenticated My Info flow. The page displays this notice before export:

> This export contains your Platform-V account data only. Your game progress and other game data are hosted separately by the game servers and are not included. Requesting game-server data through this guest export feature is not currently supported.

Guest export must not require Discord linking or introduce email collection/delivery. Partner-server export support for guests is deferred to a future iteration. Linked players may request a combined package through Natara. The guest PV-only export flow is implemented through the My Info page and a five-minute, one-use browser download handoff. Real-client download compatibility remains untested; the private link can be opened in a normal browser.

PV signs every new ZIP. See [signed exports](signed-exports.md) for service coverage, the bridge format, private delivery, oversized files and verification.

## Native account unregistration

With player services enabled, protected transport forwards `POST /account/Unregister` to the decoded account backend. The recovered client submits form fields `app_code`, `app_ver`, `market`, `platform`, `pvid`, and `otp`; authorization uses the configured app code and current PVID/OTP. Both guests and Discord-linked accounts are supported. The initiating My Info UI must obtain explicit confirmation; the native form has no separate confirmation field. Do not expose this decoded backend directly as a browser endpoint; the static My Info page uses an authenticated browser flow with CSRF protection.

Success returns code 1 and `ret_data.delete_at` after the freeze and durable request commit. For a guest, `ret_data.cancel_code` is returned once. Invalid or expired/replaced credentials and frozen accounts return code `3`; malformed forms return `2`; registry/storage failures and a last-PV-owner deletion block return `14`. All logical responses use HTTP 200 with an object `ret_data`. Unsupported methods return 405. Never log recovery codes. The native success callback clears local account information and returns to launch. A repeated call after deletion returns `3`; this route has no replay guard by default.

### Deletion grace period

`ACCOUNT_DELETION_GRACE` defaults to `168h`. Choose whole minutes from one minute to 31 days. Every request carries its own absolute deadline. Access stops immediately, owned worlds become unavailable and browser sessions, game OTPs, export snapshots and linking attempts are invalidated. Existing external copies and backups follow their own retention policies.

- During `scheduled`, a linked player can use Natara’s **Cancel deletion**. PV queues a private safety notice subject to global mute. The notification uses the existing `resume_at` time field for the cancellation deadline. A delivery failure never extends the deadline.
- Guests must save the single-use code shown in My Info. Enter it on the same service’s account support page. Only a digest is retained. The stock native Unregister callback may discard the response and clear local credentials. Prefer My Info, and keep local guest data. Cancellation restores eligibility subject to prior suspensions. It does not sign the user in or replace lost credentials.
- At or after the deadline, the worker checks the same request ID, current ownership, last-owner restriction and freeze before erasing PV data and recording recipient work atomically. A cancelled or duplicate job is harmless. Permanent PVID reservations remain. Registry and photo cleanup continue under `pending`. Completion is local and downstream progress is separate. Standalone workers without Queue check due local requests once per minute and retain the recipient outbox.
- The native login verifier for a frozen guest is preserved solely to allow the original installation back in after cancellation. Linked accounts rotate their login credential and must authenticate again.

## My Info statistics

The authenticated Natara `GET /internal/natara/v1/players/me` summary includes `statistics`. The same object is included in account data exports, and the PV service exposes it internally for the static My Info page. It contains:

- `joined_at` and `account_age_days`: original PV account creation and completed 24-hour periods since creation.
- `discord_linked_at` and `discord_linked_days`: linking date and elapsed days for anniversary displays; null for guests.
- `worlds_visited` and `world_timeline`: distinct recorded server IDs with first/last login times, ordered by first visit and then ID. Resolve IDs through the server catalog for display names. These are PV account logins, not proof of completed gameplay login.
- `days_adventuring`: registration day plus distinct later UTC dates on which PV successfully authenticates the account. Skipped dates do not count. Storage retains only the tally and its last counted UTC date, with no per-date activity log. A backwards clock does not increase the count until a date later than that high-water date is observed.
- `last_login_at`, `previous_login_at`, and `seconds_since_previous_login`: the latest two distinct successful authentication timestamps and elapsed seconds from the earlier timestamp to the summary observation time. Registration establishes the first timestamp. Same-second authentication does not displace the previous value. A later successful retry is another authentication; PV cannot infer separate app launches from it. Failed authentication, OTP validation, summary reads and token lookup do not increment activity.
- `tracking_since`: start of the aggregate login/day tally. Existing accounts are not backfilled from incomplete visit history: activity fields remain zero/null until their next successful login. `world_history_since_creation` separately identifies whether existing visit coverage is complete.

Activity updates commit in the same SQLite transaction as registration or OTP rotation, persist across restarts, and are removed with account deletion. The retained timestamps do not measure play time. No gameplay milestones or daily activity history are collected by this feature. My Info renders these statistics through the authenticated browser summary.

## Independent localized static pages

All account pages and maintenance have independent English, Korean, Japanese, Simplified Chinese and Traditional Chinese HTML documents. GetBaseInfo expands `{locale}` in configured URL-list addresses; native language codes `zh`/`zh-hant` map to `zh-CN`/`zh-TW`. My Info validates its ticket at `/web/account?lang=...` and redirects to the localized page. The browser session and OAuth attempt preserve this selection through linking, completion and export. Page headings and maintenance explanations are not rewritten by JavaScript. Runtime account data/errors use messages already present in each page's HTML. See [web hosting](web-hosting.md) for paths and editing guidance.

New PV export snapshots include nickname confirmation, normalized uniqueness key, assignment time/source and structured Natara approval metadata, plus retained Discord discriminator and profile photo revision. Both guest browser exports and linked-account exports use this snapshot builder. Credentials and browser capabilities remain excluded; existing signed snapshots are unchanged.


## Native game notification preferences

The native GetOption/SetOption APIs and Natara GET/PATCH
`/internal/natara/v1/players/me/game-notifications` share account-bound storage.
Guests can save choices; Natara edits only the linked actor's own preferences.
Chat can deliver opted-in DMs. World mute suppresses gameplay and maintenance for one world. Global mute covers all private notifications including suspension notices. See [notification controls](game-notification-preferences.md). Push-token registration stays unpublished.
See [the schema, option IDs and integration workflow](game-notification-preferences.md).
Existing `/players/me/notifications` account-alert settings remain separate.

## Independent account workers

Enable in PV with an HTTPS origin in `ACCOUNT_QUEUE_ORIGIN`, a CA file in
`ACCOUNT_QUEUE_CA`, and separate mounted client certificate and key files.
Use both suffixes `_CERT` and `_KEY` for each prefix below.

| Prefix | Queue permissions |
| --- | --- |
| ACCOUNT_QUEUE_PV | Publish account-export and account-delete |
| ACCOUNT_QUEUE_EXPORT | Consume account-export |
| ACCOUNT_QUEUE_ERASURE | Consume account-delete and publish account-delete-chat and each approved account-delete-world-ID |

Keep `SERVICE_MESSAGES_CONFIG_FILE` configured for recipient routing. Configure
the same identities and subscriptions on every PV instance. Run the worker
loop against the same local database. Each pass checks for new work every two
seconds when idle. Missing broker settings prevent publication. Outstanding work remains local
until configured, subject to the normal notification and export deadlines.
See the [cutover guide](service-message-queue.md).

Natara receives a pending request ID. Poll the individual request until completed
before fetching the signed export. A premature download returns 202 with status.
The encrypted snapshot records request-time PV data. The worker signs it once.
Deletion invalidates pending and completed snapshots immediately. One-use browser
exports remain synchronous. Browser exports cover PV only. Natara can collect Chat and game data as described below.

The request revokes access immediately. At the deadline PV records recipient work in the local erasure transaction.
The parent worker finishes registry and photo cleanup. The relay sends Chat the
Discord ID, immutable event ID and original UTC cutoff, and each visited world
only its PVID. PV reports recipient completion after observing a done receipt.
An in-flight submission cannot be cancelled locally because its acknowledgement
may have been lost. Review queue dead letters and privacy_queue_work_pending
warnings, correct the cause and redrive the original job before receipt expiry.
Do not infer downstream completion from PV completion.

For a disposable empty workflow broker on loopback port 19443, set
`TEST_PRIVACY_QUEUE_DIR` to the absolute generated workflow credential root
and `TEST_PRIVACY_RECIPIENTS=1` to exercise both recipient acknowledgements with
`go test ./internal/player -run TestPrivacyWorkers -count=1`. Omit the second
variable only to leave synthetic work for separate Chat and world tests.

## Combined Natara exports

Use the workflow queue profile. Grant the export identity consume access to
export-results and publish access to export-chat and each export-world-ID.
Set `"exports": true` on Chat in SERVICE_MESSAGES_CONFIG_FILE to enable
Chat contributions. For games, the registration fields below replace the
per-subscription exports switch. Configure a separate mTLS recipient for
Chat and one for each world. Confirm each operator's
participation and player disclosures before enabling collection.

ACCOUNT_EXPORT_WINDOW defaults to 5m and accepts Go durations from 1s to 10m.
PV persists the request-time platform snapshot, Chat entry and distinct
visited worlds before dispatch. Unsupported services require no wait.
Each participating service receives its own random part_id and only its
Discord user ID or PVID. It must upload before acknowledging the job.

    POST /internal/services/v1/messages/export
    Content-Type: application/json

    {"part_id":"opaque-value-from-job","status":"completed","data":{"save":null}}

Use declined or too_large without data if necessary. Maximum body 2 MiB,
combined contribution data 4 MiB. The first accepted response wins. HTTP 200
means accepted. HTTP 410 means closed or unknown to this certificate.
Stop retrying both. Retry transient failures. Keep identifiers out of logs.

PV signs when no participants remain pending or the local deadline passes,
even if the broker is unavailable. Each signed payload includes export_version,
generated_at, complete, server_history_complete, platform and contributions.
Each contribution records service, optional server_id, status and successful
data. Missing history, unsupported, declined, failed, expired, cancelled or
oversized contributions produce a partial export. The platform object's
game_data_included flag describes only that section. Signatures attest to
what PV received. They cannot certify the truth of a partner's claims.
Schedules and erasure requests retain their existing semantics.

## World account capabilities

A world owner or PV owner can declare two independent booleans on
`POST /internal/natara/v1/servers` or change them with
`PATCH /internal/natara/v1/servers/{id}`. Use the normal registry ETag and
idempotency key. Omitting a field in PATCH preserves its value.

    {"supports_export":true,"supports_deletion":false}

New records start with both off. Older records preserve their previous
deletion behavior and start with exports off. Reconfirm export support
in Natara after upgrading, even if the old game subscription set exports.
Ownership transfers preserve both settings. The new owner must accept
the operator agreement. A declaration grants no
certificate, subscription, broker role or access to another server.

PV snapshots declarations at request creation. Unsupported exports are
listed immediately. Unsupported deletion requests remain blocked with
`deletion_unsupported` for follow-up. A PV owner may resume after support
and a recipient are configured, or record manual resolution. Changing a
flag does not recall existing work. Drain accepted jobs before retiring a
worker. Do not use transient readiness failures to change declarations.
