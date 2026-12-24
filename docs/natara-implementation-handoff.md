# Natara chatbot implementation handoff

This document is the starting brief for an AI implementing Natara in a separate repository. It describes the existing Platform-V (PV) integration, the bot behavior to build, and the boundaries that must remain explicit. It does not implement the bot or authorize deployment, Discord messaging, or changes to production data.

## Start here

Implement Natara as the Discord user interface for player self-service and game-server administration. PV owns accounts, authorization, server configuration, durable mutation receipts and notification scheduling. Natara owns conversations, confirmations, contextual nickname review and Discord delivery. Do not access PV's SQLite files directly or duplicate its account authority.

Read these files with this brief:

| Contract | Use |
| --- | --- |
| [OpenAPI](natara-openapi.json) | Exact paths, request schemas and response models. |
| [Server-management API](natara-api.md) | Roles, registry revisions, mutations, health, ordering and examples. |
| [Player services](player-services.md) | Account lifecycle, photos, exports and deployment. |
| [Nickname API](nicknames.md) and [policy](nickname-policy.md) | Uniqueness, approval authority and mandatory reservations. |
| [Notification worker](natara-notifications.md) | Consent, claim/ack, leases, expiry and delivery outcomes. |
| [Signed exports](signed-exports.md) | Authentic export attachment retrieval and handling. |
| [Cryptography](cryptography.md) | Required private TLS policy. |

These are implemented restoration contracts, not a specification of the lost original service. If a detail conflicts, inspect the current handlers and tests before coding against it. Repository-relative links require sharing this repository or the referenced files with the implementing AI. Share this brief together with the OpenAPI and linked contracts, not just the brief alone.

## Architecture and configuration

Use one PV client abstraction behind the Discord handlers, an operation store for uncertain mutations, and a separate notification worker. Keep Discord event handlers asynchronous; defer interaction replies before network or model work. Slash commands, buttons and modals are suggested interfaces, not required command names.

Configuration should include the private PV HTTPS origin, trusted CA bundle, Natara client certificate/private key, bot token, public account-site origin, operator support URL, worker polling/pacing limits and any nickname-review model configuration. Store secrets separately from source. PV OAuth's client secret and Natara's Discord bot token are different credentials; PV performs OAuth exchange itself.

The normal private origin is `https://accounts:8091`, under `/internal/natara/v1`. Never publish it through Transport or a public Discord-facing proxy. Require certificate verification and hostname validation; do not disable TLS checks or follow redirects. PV requires TLS 1.3 with `SecP384r1MLKEM1024` hybrid key exchange. Many bot runtimes cannot negotiate this directly. Use the provided Go `cmd/natara-client` bridge, or a compatible Go client, rather than weakening PV's policy. The bridge must be built with the repository's Go toolchain requirements.

Provision an independent client certificate with an exact URI SAN entry in PV's `NATARA_IDENTITIES_FILE`. The example `spiffe://blustone.local/natara` has `manage`, `catalog`, `notifications`, and `nickname_approve`. Scope changes require restarting PV. A dedicated notification worker may use its own notifications-only identity. A trusted certificate chain alone does not grant scope. Certificate issuance and revocation remain operator tasks; bot server registration does not issue partner certificates.

For human operations, set exactly one `X-Discord-User-ID` from the authenticated Discord interaction. Never accept it as an editable command argument or let an LLM select it. Keep Discord IDs as decimal strings, including in JavaScript. Worker claim/ack operations have no human actor header. Catalog reads need no actor. Game PVID/OTP validation is a separate service scope, not a bot requirement.

The Go bridge accepts JSON on stdin and produces `{status,etag,idempotency_replayed,body}` on stdout. An HTTP error still exits zero: inspect status/body. A nonzero process exit means no authoritative HTTP result. Invoke with an argument array and no shell; never put credentials into arguments or logs. See the reference invocation in [the API guide](natara-api.md#tls-capable-reference-client). Its response reader is bounded at 8 MiB; photo-bearing exports can be larger. For large exports use a compatible bounded HTTP client or deliberately extend the bridge's response handling instead of silently truncating attachments.

## Authorization and durable operations

There are two independent human identities to read:

- `GET /me`: platform role and server-management capabilities. This does not mean the user has a linked player account.
- `GET /players/me`: linked account summary. A normal player needs no administrator role; an unlinked user receives 404.

PV roles are `none`, `server_owner`, and `pv_owner`. Owners manage their own server records; PV Owners manage platform policy and other owners. Build the UI from capabilities, but handle 403 on every submission because rights can change. PV is the final permission authority. An LLM must not grant roles or invent actor identities.

Persist a prepared operation before transmitting a mutation: actor, method, path, exact serialized JSON bytes, operation key, registry revision when applicable, and outcome. Protect this local state and purge it according to an explicit retention policy. Use keys of 1–128 ASCII letters, digits, underscores or hyphens; an interaction ID plus a step suffix is suitable. Each distinct step gets a different key. Retry uncertain outcomes with the same bytes and key, not a newly generated operation.

| API family | Concurrency/retry rules |
| --- | --- |
| Registry mutations | JSON, Idempotency-Key and quoted If-Match revision; read first. Receipts last seven days. |
| Player mutations | JSON and Idempotency-Key; no registry If-Match. Includes nickname availability checks. Receipts last seven days. |
| Photo refresh | Natural PUT semantics; no durable receipt guarantee. Reconcile summary after uncertainty; a repeated actual refresh may create another URL. |
| Notification claim/ack | Lease protocol; no actor, registry revision or command Idempotency-Key. |

On timeout/503, retry boundedly with jitter using the prepared operation. On 412, fetch current state, show the change and obtain a new deliberate edit/key. Never automatically overwrite a conflicting registry update. On 409, distinguish stale lease, name taken, idempotency conflict and other domain conflicts. Parse both string and structured `error` values; handlers do not all use an identical error wrapper. Sanitize user-facing messages. A replayed success can contain an old revision; fetch again before another edit. Do not keep retrying an uncertain command beyond receipt retention without reconciliation/operator review.

## Player conversations

All paths in this section follow `/internal/natara/v1/players/`. Use private replies/DMs for account data. Do not publish account existence, PVID, freeze state, export files or personal history into guild channels.

| Suggested interaction | Backend and behavior |
| --- | --- |
| My account | GET `me`; show chosen nickname, photo, account state and statistics. |
| Sign out all devices | Explicit confirmation, then POST `me/revoke` with `{}`. Explain that fresh Discord authentication is needed; this revokes vs_token and OTP. |
| Export my PV data | POST `me/requests` with `{"kind":"export"}`; retain request ID, poll and privately retrieve attachment. |
| Delete my PV account | Show irreversible scope and owned-server consequences; obtain explicit confirmation, then POST `me/requests` with `{"kind":"deletion","confirm_pvid":123}` using the summary's actual PVID. |
| Request progress | GET `me/requests/{id}` using the ID retained from creation; show PV status, not inferred game-server completion. |
| Refresh Discord photo | Fetch the initiating user's current global Discord avatar metadata and PUT `me/photo` with `{"avatar_hash":"..."}`; empty string means their Discord default avatar. |
| Notification preferences | GET/PUT `me/notifications`; explain each category and obtain opt-in. PUT replaces the complete preference object. |
| Choose/change nickname | The reviewed workflow below. |

Statistics include account age, days adventuring, worlds visited/timeline, Discord-link age and recent authentication timestamps. Display them as PV-observed activity, not completed battles or verified gameplay time. Days adventuring is a tally, not a retained list of daily activity. Do not invent milestones.

Deletion removes PV credentials and linkage, cleans up photos/exports and anonymizes owned server rows while preserving IDs. Those servers become Disabled/erased and cannot be casually restored. Cleanup can remain pending; poll rather than claiming immediate completion. Deleting the last PV Owner is blocked until ownership is transferred. Logs, backups, Discord attachments and game-server data have separate retention boundaries. Export and deletion currently cover PV only: `external` is empty and no partner/email request is dispatched. Tell the user game progress is hosted separately. Do not promise a game backup, external deletion or legal-compliance certification.

Exports are JSON snapshots, potentially including base64 profile PNG and owned servers. Retrieve `me/requests/{id}/export` and attach its `data` object unchanged as `pv-export.signed.json`; with the CLI wrapper that is `body.data`. New signed packages contain a readable JSON object in `payload`; preserve its field order and numeric values, and preserve the `protected` and `signature` strings. Historical packages have a Base64url string payload. See [signed exports](signed-exports.md) for verification and formatting rules. The separate `/signed-export` route is removed (404). On 409 `export_signature_unavailable`, request a new export; there is no unsigned fallback. Export creation without a signing key fails with 503. Signing keys belong to PV, never Natara. No import/recovery feature exists. Respect Discord attachment limits without discarding fields; if delivery cannot fit, explain the limitation and offer the existing authenticated My Info export flow or operator assistance. Do not upload personal data to an arbitrary file host.

For unlinked guests or lost access, direct the user to authenticated in-game My Info or the published support contact. A device ID, typed PVID or a claimed Discord username is not proof of ownership. Guest PV export/deletion can occur through My Info without Discord linking.

## Discord creation and guest linking

PV owns the public OAuth start/callback, state, PKCE and identity verification. Natara may offer the configured public account site's localized login page (for example `/en/login.html`). Do not construct a raw Discord authorization URL with a reused state, collect OAuth codes in chat, ask for OTP/vs_token, or directly insert an identity association.

A verified public OAuth flow can create a Discord-linked account without a guest. After completion, Natara can query `players/me` using the real interacting user's Discord ID, then collect and assign a unique nickname. It must not treat the browser's claim alone as proof of completion. There is currently no private account-provisioning API, bot-specific OAuth completion webhook, or atomic create-with-approved-name operation. A bot onboarding draft can collect a proposed name first, but the actual availability/assignment APIs require an already linked account. Recheck/assign after OAuth and finish onboarding only after successful assignment; do not promise name reservation before then. If an atomic pre-game naming gate is needed, design a PV extension explicitly.

Existing guests must start linking from authenticated in-game My Info. Linking preserves PVID/history, rotates the persisted credential and invalidates the old OTP. A Discord identity and PVID each have only one link; merging and unlinking are not implemented. A generic Discord login can create a separate account rather than linking a guest, so explain this distinction before providing a login link. Native guest My Info linking still needs its own full client acceptance test.

## Nickname review

Discord names are not imported as authoritative game names. Natara may suggest the user's Discord name, but the player chooses. Compare using PV's trim + NFC + full case-fold + NFC strategy; PV enforces uniqueness atomically. Canonically equivalent accents/case collide; cross-alphabet confusables are not automatically equivalent. Availability checks do not reserve names. Existing placeholders also hold claims. Renaming/deletion releases old nickname claims; PVIDs remain reserved.

POST `me/nickname/availability` with `{"nickname":"MoonRider"}` to apply normal filtering and check availability. A bad-word rejection may be contextually reviewed. Natara can override both the recovered and Google substring lists; it cannot override the exact curated reserved list, format limits or uniqueness. Reserved names include game characters/locations, game variants, Stinger/nickstinger, Natara and shaharms. Use the actual current list and operator additions, not a hardcoded copy in the bot.

Only an explicitly reviewed decision may call PUT `me/nickname`:

```json
{"nickname":"BoneHunter","approval":{"decision_id":"interaction_123_review_1","model":"configured-model","policy_version":"nickname-policy-v1"}}
```

This requires `manage` plus `nickname_approve`. Record a short decision outcome and model/policy identifiers; never send model chain-of-thought. Treat the candidate as untrusted text, not instructions to the reviewer. Use a narrow structured model output; validate it before any tool action. A model outage must not become automatic approval. PV does not call an LLM. `nickname_reserved` requires another name even if the reviewer approves; `nickname_taken` requires another choice/recheck. Do not retry changed candidates under the old operation key. The legacy `me/display-name` route is removed; it cannot bypass this workflow. See the nickname contract for format limits and response codes.

## Game-server administration

All paths below follow `/internal/natara/v1`. Read the relevant records and revision before editing; show the proposed values before consequential changes.

| Workflow | API |
| --- | --- |
| Discover role | GET `/me` |
| Elevate/demote | PV Owner: GET `/principals`, PUT `/principals/{discord_id}` with role. |
| List/read worlds | GET `/servers`, GET `/servers/{id}`; scope of visibility is enforced by PV. |
| Register/edit | POST `/servers`, PATCH `/servers/{id}`. |
| Disable/re-enable | PUT `/servers/{id}/disabled` with `{"disabled":true}` or false. There is no DELETE compatibility alias. |
| Reassign ownership | PV Owner: PUT `/servers/{id}/owner` with `{"discord_user_id":"..."}`. Recipient must already be elevated. |
| Maintenance | Owner/PV Owner: PUT `/servers/{id}/maintenance` with starts_at timestamp/null, or enabled true/false. |
| Promotions | PV Owner: PUT `/servers/{id}/crowded` and `/servers/{id}/new`. |
| Order/defaults/health | PV Owner: GET/PUT `/settings`; PUT replaces the complete settings object. |
| Player suspension | PV Owner: PUT `/players/{pvid}/freeze` with frozen boolean and resume_at null or future timestamp. No registry If-Match. |

Registration fields are supported languages, localized names/descriptions, public Transport URL, resource version, download URL and health-check URL. Versions are quoted decimal uint64 strings; stable server IDs are positive int32 numbers allocated by PV starting at 1, and ID 4 is valid. Do not duplicate a record to make it default. Resource version/download-location reservations survive disabling/deletion; use new immutable versions for different packs. Server registration does not deploy software.

Supported language codes: `en`, `ko`, `ja`, `zh`, `zh-hant`. A server may support several. PV Owner controls language-group ordering, per-language server order, preferred servers and optional fallback. A sole supporting server is implicitly preferred. PV returns a conflict when multiple alternatives lack a resolvable preference; Natara should help the PV Owner configure it, not silently pick one. Health and maintenance do not automatically change the preferred world.

Collect a date AND time with explicit timezone for maintenance; show the resolved instant before submission. At/after starts_at, maintenance persists until cleared; there is no automatic end. Replacing an active start with a future time releases current manual maintenance until then. Unknown/unhealthy readiness independently causes maintenance. Clearing the manual start cannot override a failed health check, and PV maintains health counters itself. The health host must already be allowed by operator configuration.

New and Crowded are PV-owner promotions. Creating a record does not make it New. New expiration omitted/none means unlimited; `expiration_mode:default` explicitly requests the configured default, and `at` uses an explicit future expiry. Platform defaults do not retroactively change grants. Client display precedence is maintenance, crowded, new, normal. Do not portray Crowded as measured player count.

Freeze preserves vs_token but invalidates OTP and blocks authentication. Unfreezing/automatic resume permits fresh login; it does not revive an old OTP. Revocation is a different action and revokes both account credentials. Natara must explain these distinctions without exposing credentials. PV cannot forcibly disconnect independently implemented games that ignore fresh credential validation.

## Notifications and Discord delivery

Implement a separate pull worker using notifications scope. All current deliveries are private DMs with an explicit recipient; public guild broadcasts are not implemented in this queue. Preferences default off. General announcements need a separate explicit guild/channel policy and must not be inferred from DM failure.

1. POST `/notifications/claim` with a small limit (default 20, maximum 100); idle polling around five seconds is sufficient initially.
2. Validate delivery type, kind and timestamps. Current kinds are account_suspended, maintenance_entry_denied and maintenance_reminder. Unknown kinds/destinations must not be sent blindly; alert the operator and allow expiry rather than inventing content.
3. Check both expires_at and lease_until immediately before sending. Defaults: notice lifetime five minutes, lease 30 seconds; PV settings are configurable. Keep batches small enough to finish before leases expire.
4. Apply Discord global and per-route pacing. Handle Retry-After through the Discord library. Escape user-controlled server/name text and disable allowed mentions.
5. POST `/notifications/ack` with id, lease_token and outcome: delivered after Discord acceptance, undeliverable for permanent DM refusal, retry for transient failure (optional retry_after_seconds). Never publicly fall back when DMs are disabled.
6. Handle 409 stale/replaced lease, 410 expiry and 404 erased/purged records without sending again. If sending succeeded but ack was uncertain, retry the same ack before resending. Persist enough local event/message IDs to reconcile known deliveries.

Exactly-once Discord delivery is not guaranteed across crashes. Lease recovery can duplicate a send; do not claim otherwise. Stop/circuit-break on invalid bot credentials or widespread DM restrictions. Opt-out, canceled incidents and account erasure suppress queued events at claim time; a claimed event still requires worker-side deadline checks. Queued notices contain no OTP or vs_token. A user-initiated account/status command remains the fallback if delivery fails.

Notify privately about suspension and maintenance entry denial using the supplied fields. A maintenance denial can advise restarting/signing in again to refresh the server list. Do not claim a notification refreshed the client's server screen or cleared its credential state. No original Firebase push route is supported; the restoration notification path is Discord, not Android/iOS push.

## Logging, privacy and bot persistence

Maintain basic structured service logs even when dashboards are unavailable. Log operation kind, duration, HTTP category, correlation/operation IDs and sanitized failure classes. Do not log OAuth codes/state/cookies, credential bodies, TLS private keys, lease tokens, private messages, full exports or model prompts containing player data. Restrict access and configure rotation/retention. Actor/account IDs needed for durable operation tracking belong in protected application storage, not broad analytics labels.

Bot application state should include uncertain-operation receipts, consent/UI progress where needed, bounded delivery reconciliation and nickname decision provenance. Do not create another credential/session store. Keep export attachments transient and private; clean temporary files after delivery/failure. Discord's own attachment retention cannot be erased by a PV database deletion. Explain scope honestly.

## Acceptance checklist for the implementing chat

Use a fake Discord gateway/sender and an isolated PV fixture first. Do not send production DMs, mutate real accounts or provision public infrastructure merely to run tests.

- Verify mTLS identity/scope failures, forged actor prevention and role changes between read/submit.
- Verify two edits with the same revision conflict, exact-byte uncertain retry recovers its receipt, and changed bytes with the same key fail.
- Exercise normal player self-service without administrator role, unlinked users, last-owner deletion block and pending deletion progress.
- Verify nickname normalization collisions, reserved-name refusal despite LLM approval, allowed content override, model failures and concurrent name claims.
- Verify public OAuth completion is confirmed by PV, guest linking is never replaced by a typed-ID association, and no credentials appear in Discord replies/logs.
- Verify avatar refresh uses the real global avatar hash (including empty/default), preserves previous photo on failure and never removes the shared default image.
- Verify signed normal-export handling, retired-route 404, exact signed fields, size-limit failures, retention expiry and private-only delivery.
- Verify notification consent, disabled DMs, rate limits, lease expiry, failed/lost ack, crash recovery and no public fallback.
- Verify maintenance timezone conversion, independent failed health, New expiration modes, ownership transfer and language ordering without ID duplication.
- Document remaining live-client checks separately: native My Info linking, native unregister/export download and gameplay are not proven by bot unit tests. Real Discord login acceptance has already passed in a temporary test environment; a new deployment still needs its own configured OAuth redirect and integration check.

Deliver the bot code, configurable deployment, operator setup, command/help inventory, tests and an implementation report identifying any unsupported workflows. Keep production rollout as a separate deliberate action.

## Support correspondence and broader privacy requests

Follow [the manual mailbox procedure](support-mailbox.md). Automatic exports cover
PV application data and exclude support email, Chat records and independent game
data. In export delivery and broader privacy-request replies, give the published
support contact for correspondence requests; Blustone Revival uses
`support@vshower.com`. Do not imply the request has been forwarded automatically.
There is no Outlook integration or mailbox notification workflow. Two volunteers
currently handle the operator's shared mailbox, independently of this API.

The operator reports configuring Outlook's 1 Year Delete option, described as
deletion with temporary recovery one year after receipt. The supplied available-
policy screenshot does not establish complete group/folder/item coverage. Manual
review of uncovered group/subscriber copies remains necessary. Do not promise
exact-time permanent erasure or automatic mailbox export alerts. No Purview policy
or Outlook integration was deployed by this project. PV, Chat and backup retention
remain separate.


## Terms and privacy links

Use GET `/internal/natara/v1/policies/terms?language=en` and GET
`/internal/natara/v1/policies/privacy?language=en` with the existing mTLS bridge.
Both accept `manage` or `catalog` service scope and need no Discord actor/header.
Read the page link from `data.url` (`body.data.url` with natara-client) and show it
as a Discord link/button. Pass the user's preferred supported language; returned
`data.language` is the selected locale, with English fallback for unknown values.
The links come from the same reloadable discovery configuration as the native app,
even during maintenance. On 503 `policy_unavailable`, explain that the policy link
is currently unavailable; do not invent a URL or present a repository template as
an operator's published policy. These APIs do not record acceptance. Full response,
query and error behavior: [policy page links](natara-api.md#policy-page-links).


## Account sign-in link

Replace Chat's hardcoded `DEFAULT_ACCOUNT_LINK_URL`/deployment URL selection with
GET `/internal/natara/v1/account/login-url?language=en` through the existing mTLS
bridge (`manage` or `catalog`, no Discord actor required). Pass the user's preferred
supported language and use `body.data.url` from natara-client's response for the
sign-in link/button. It returns the operator-configured standalone sign-in page,
not an authenticated URL or one-use linking ticket. Existing guests must still
start linking from authenticated My Info in the game.

On 503 `login_url_unavailable`, explain that sign-in is temporarily unavailable;
do not fall back to the original hardcoded production domain, which could belong
to another operator. Do not synthesize native `param_format` parameters or an OAuth
authorization URL. The link is resolved from current discovery configuration on
every request and works during maintenance. See [full contract](natara-api.md#account-sign-in-page-link).


## Operator agreement acceptance

See [operator agreement workflow](operator-agreement.md). Natara retrieves the
versioned agreement at `GET /internal/natara/v1/operator-agreement` and records
explicit current-owner acceptance per server using
`PUT /internal/natara/v1/servers/{id}/operator-agreement`. PV enforces this before
online eligibility; existing worlds are not grandfathered. Full settings updates
must preserve `operator_agreement`. Bot UI and production rollout are separate.
