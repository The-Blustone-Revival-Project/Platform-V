# Natara integration guide

See [world records and voluntary resets](world-records.md) for the supports_reset registry capability, private player confirmation API and queue grants.

This is the implementation contract for the Natara Discord bot's **server-management** integration with Platform-V. The API and health worker are implemented in this repository. Player-account operations share the internal listener and are documented separately in [Player services](player-services.md). Discord OAuth and the browser account flow use the separate public web listener.

For bot workflows and an AI implementation brief, start with [Natara implementation handoff](natara-implementation-handoff.md).

Machine-readable contract: [natara-openapi.json](natara-openapi.json). Approved policy: [server-registry-decisions.md](server-registry-decisions.md). Do not expose these routes through the public transport adapter.

## Connection and identity

The private origin is normally `https://accounts:8091`, with route prefix `/internal/natara/v1`. It requires TLS 1.3, hybrid P-384 + ML-KEM-1024 (`SecP384r1MLKEM1024`) and a trusted client certificate. There is no insecure management mode. X.509 certificate signatures remain conventional; see [cryptographic policy](cryptography.md).

PV checks both the verified certificate chain and an exact URI SAN allowlist. The supplied identity file gives `spiffe://blustone.local/natara` the `manage`, `catalog`, `notifications` and `nickname_approve` scopes; `spiffe://blustone.local/discovery` has only `catalog`. A transport adapter certificate is not a management identity, even if its chain is trusted. Identity-file changes require restarting PV; role changes through the API take effect immediately. Removing Natara's entry revokes its access without requiring removal of catalog-only clients. An explicit empty `{}` allowlist denies all API identities but still permits existing account routing and health checks to run.

All management requests include **`X-Discord-User-ID`**, the initiating user's canonical decimal Discord ID as a string. The catalog and policy-link routes do not require an actor. Natara must obtain this ID from the authenticated Discord interaction, never from an editable command parameter. mTLS proves Natara's identity, not the human's: PV trusts Natara's actor assertion and then independently enforces the stored permissions. Do not convert snowflakes to JavaScript numbers.

### TLS-capable reference client

Build `go build -o natara-client ./cmd/natara-client`. The same command can be built with the existing Dockerfile using `--build-arg COMMAND=natara-client`. It reads mutation JSON from stdin, never follows redirects, and returns one JSON object:

```json
{"status":200,"etag":"\"3\"","idempotency_replayed":false,"body":{"data":{},"revision":3}}
```

The bot can invoke it using a subprocess **argument array**, with no shell. Example Python:

```python
import json, subprocess

def pv_request(actor_id, method, path, payload=None, revision=None, operation_id=None):
    args = ["/app/natara-client", "-base-url", "https://accounts:8091",
            "-ca-file", "/run/secrets/pv_ca", "-cert-file", "/run/secrets/natara_cert",
            "-key-file", "/run/secrets/natara_key", "-actor", str(actor_id),
            "-method", method, "-path", "/internal/natara/v1/" + path]
    if revision is not None:
        args += ["-revision", str(revision)]
    if operation_id is not None:
        args += ["-idempotency-key", str(operation_id)]
    result = subprocess.run(args, input=json.dumps(payload) if payload is not None else "",
                            text=True, capture_output=True, timeout=25, check=True)
    return json.loads(result.stdout)
```

An HTTP rejection still produces structured stdout and process exit 0; inspect `status` and `body.error`. A process failure/nonzero exit means there is no authoritative HTTP result. Retrying a mutation must reuse its original operation ID, revision and JSON bytes. Python's call above must serialize a retry the same way; persist the prepared JSON if reconstructing a dictionary could change key order. Use `asyncio.create_subprocess_exec` or run this blocking example outside the Discord event loop. Defer Discord interactions before network work, and do not log certificate keys or unredacted input/output bodies.

## Permissions

| Actor role | Allowed operations |
| --- | --- |
| None | Read own `/me`; no administration. |
| Server Owner | Register servers as themselves; list/read/update/delete their own servers; declare/clear manual maintenance. |
| PV Owner | All server administration; elevate/demote users; reassign servers; control Crowded/New, ordering, preferences, fallback and health policy. |

An elevated Server Owner can register without per-record approval. Registration always assigns the authenticated actor as owner, allocates a fresh ID and starts with `new:false`, `crowded:false`, `maintenance_starts_at:null`, and health `unknown`. Re-registration never earns promotion. To register on another user's behalf, a PV Owner can create and then explicitly transfer the record.

Registration is directory configuration: it does not deploy a game server, issue certificates or grant a partner transport-session lookup access. Those remain infrastructure/PKI operations.

Role removal does not delete owned servers; those users lose management access until elevated again or records are reassigned. The last PV Owner cannot be demoted. Changing bootstrap environment variables on a later restart does not restore roles removed through the API.

Requesting account deletion immediately disables all owned servers and removes
them from preferred, fallback and ordered discovery lists. Cancellation restores
account access subject to moderation restrictions. Servers stay disabled until
an authorized administrator explicitly enables them with a fresh request to
`PUT /internal/natara/v1/servers/{id}/disabled`. Review routing preferences
separately. During deletion, creation, transfer to the pending owner and
re-enabling their servers are blocked. Final erasure retains numeric tombstones.

Natara discovers resources with `GET /resources`. The list always includes the self account route. Player actions check linkage independently. A server owner receives platform registrar access and owned worlds. A platform owner receives platform owner access and all non-erased worlds. Each world includes localized names and distinguishes owner from administrator. Discovery never authorizes a mutation. Handle 403 even after a successful read. Escape owner-supplied names/descriptions when rendering Discord messages and disable unintended mentions.

## Requests, revisions and retries

Responses use ordinary JSON, **not** PV transport encryption or `result_code`/`ret_data`:

```json
{"data":{"discord_user_id":"1001","role":"pv_owner"},"revision":1}
```

The synthetic IDs in these examples are intentionally short; production uses real Discord snowflakes. Registry reads and mutations return `ETag: "N"` and the configuration `revision`; policy-link reads do not use registry revisions. Health probes and passage of time do not increment this configuration revision, so live health or effective New status can change while the revision stays the same. Responses are `Cache-Control: no-store`.

Every mutation requires:

- `Content-Type: application/json`.
- `If-Match: "N"`, using the revision read before preparing the edit.
- `Idempotency-Key`, 1–128 ASCII letters/digits/`-`/`_`; a Discord interaction ID is suitable. Use a different key for each mutation in a multi-step command, such as `interactionID_role` and `interactionID_create`.
- A JSON object, including `{}` for DELETE. Body limit: 128 KiB. Unknown fields, duplicate properties, trailing JSON and excessive nesting are rejected.

Mutations, successful retry receipts and audit entries commit atomically. Receipts persist for seven days. A repeated actor/key with the **same method, path and exact JSON bytes** returns the original response and `Idempotency-Replayed: true`; it does not apply the action again. Different request bytes with the same key return 409. If-Match is excluded from the fingerprint, but Natara should preserve it during retries. Current permissions are rechecked even for retries; revoked rights can yield 403.

On timeout or 503, retry the unchanged request/key/revision with bounded backoff. On 412, reload and show the user the current state before resubmitting an intentional new edit with a new operation ID; do not blindly overwrite someone else's changes. A cached reply can contain an older revision and snapshot—perform a fresh read before another edit. After the seven-day receipt window, the original If-Match still prevents an uncertain old mutation from being silently repeated after intervening changes. There is no external Discord message delivery transaction; Natara should persist its own operation/outcome tracking.

## Endpoint inventory

All paths below follow `/internal/natara/v1`. Every successful operation returns HTTP 200.

| Method | Path | Scope/role | Data |
| --- | --- | --- | --- |
| GET | `/me` | manage; any actor | Own actor identity and role. |
| GET | `/resources` | manage, any actor | Scoped account, platform and world resources with permission levels. |
| GET | `/principals` | manage; PV Owner | Map of Discord IDs to roles. |
| PUT | `/principals/{discord_id}` | manage; PV Owner | Set `role` to `pv_owner`, `server_owner` or `none`. |
| GET | `/servers` | manage; administrative actor | Own records including Disabled; PV Owner sees all. |
| POST | `/servers` | manage; administrative actor | Register a server. |
| GET | `/servers/{id}` | manage; owning actor or PV Owner | Server view and effective client state. |
| PATCH | `/servers/{id}` | manage; owning actor or PV Owner | Replace supplied editable fields. |
| PUT | `/servers/{id}/owner` | manage; PV Owner | Reassign to an already elevated actor. |
| PUT | `/servers/{id}/maintenance` | manage; owning actor or PV Owner | Schedule, start or clear manual maintenance. |
| PUT | `/servers/{id}/crowded` | manage; PV Owner | Set promotional Crowded designation. |
| PUT | `/servers/{id}/new` | manage; PV Owner | Grant, renew or clear New. |
| GET | `/settings` | manage; PV Owner | Full platform settings. |
| PUT | `/settings` | manage; PV Owner | Replace full platform settings. |
| GET | `/catalog?language=en` | manage or catalog service scope; no actor required | Ordered public client-list projection. |

No generic endpoint can update ownership, promotions, order or health counters through a server-owner PATCH.

## Register and edit a server

First, a PV Owner elevates an actor:

```http
PUT /internal/natara/v1/principals/2002
X-Discord-User-ID: 1001
If-Match: "1"
Idempotency-Key: interaction_1_role
Content-Type: application/json

{"role":"server_owner"}
```

That actor registers:

```http
POST /internal/natara/v1/servers
X-Discord-User-ID: 2002
If-Match: "2"
Idempotency-Key: interaction_2_create
Content-Type: application/json

{
  "languages":["en","ja"],
  "localizations":{
    "en":{"name":"Classic World","description":"Original-style rules"},
    "ja":{"name":"Classic World JP","description":"Japanese-supported world"}
  },
  "public_url":"http://classic.example.invalid",
  "resource_version":"202612130001",
  "resource_download_url":"http://resources.example.invalid/classic",
  "health_check_url":"https://classic.example.invalid/readyz"
}
```

Example response, before health checks have admitted it:

```json
{
  "data":{
    "server":{
      "id":1,"owner_discord_id":"2002",
      "languages":["en","ja"],
      "localizations":{
        "en":{"name":"Classic World","description":"Original-style rules"},
        "ja":{"name":"Classic World JP","description":"Japanese-supported world"}
      },
      "public_url":"http://classic.example.invalid",
      "resource_version":"202612130001",
      "resource_download_url":"http://resources.example.invalid/classic",
      "health_check_url":"https://classic.example.invalid/readyz",
      "maintenance_starts_at":null,"crowded":false,"new":false,"new_expires_at":null,
      "health":{"status":"unknown","consecutive_failures":0,"consecutive_successes":0,"checked_at":null},
      "created_at":"2026-12-13T00:00:00Z","updated_at":"2026-12-13T00:00:00Z","disabled":false
    },
    "client_state":5,
    "manual_maintenance_active":false
  },
  "revision":3
}
```

Times are UTC RFC3339, with optional fractional seconds. IDs are positive signed-32-bit integers; 4 is not reserved. Resource versions are **quoted decimal uint64 strings**, not JSON numbers. For registration and PATCH, `public_url` and `resource_download_url` accept HTTP or HTTPS. For Blustone 2.8.0.1, supply direct HTTP URLs that do not redirect to HTTPS. PV preserves the supplied scheme. The `health_check_url` must use HTTPS. All three URLs must be absolute, at most 2048 bytes, without userinfo, query or fragment. Paths are permitted. The health host must be permitted in operator configuration before registration.

Supported language codes match the native client: `en`, `ko`, `ja`, `zh`, `zh-hant`. `languages` is a unique nonempty array; its first member supplies the fallback localization when a client translation is missing. Every supported language needs a localization; additional native-language translations are allowed. Names are nonblank, up to 120 UTF-8 bytes; descriptions up to 1000 bytes. Send both `name` and `description`, including an empty description when appropriate.

PATCH accepts any nonempty subset of these six registration fields. Arrays and maps replace the complete field; they do not merge. Null patch values are rejected. A localization/language change must leave the whole resulting record valid. Changing the health URL resets observed health and ignores late results from the old URL. It does not clear manual maintenance or promotions.

Manifest version reservations survive deletion. Multiple worlds may intentionally share the **same version and exact resource download location**, meaning the same published pack. That version cannot later refer to a different location; use a new stamp for a different pack/location. PV does not inspect package contents or detect content overwritten behind a URL. Publishers remain responsible for immutable versioned content and the manifest/package format expected by the client.

Transfers use `{"discord_user_id":"3003"}`. The recipient must already be a Server Owner or PV Owner. Disabling uses PUT `/servers/{id}/disabled` with `{"disabled":true}`. Explicit preferred/fallback references block disabling; a PV Owner must update those references first. Removing a supported language that currently has this server explicitly preferred is also blocked. Ordering references to a removed/deleted listing are cleaned up, preserving the order of other servers. IDs are never reused.

DELETE withdraws the registry record, not game files or player data. Re-registration receives a different ID; use PATCH for ordinary metadata/resource changes. Natara should make that distinction clear before a user confirms removal.

## Status and expiration

Crowded requests remain `{"enabled":true}` or `{"enabled":false}`.

Manual maintenance is represented solely by **`maintenance_starts_at`**, a nullable UTC date/time. It replaces the stored boolean. Use `PUT /servers/{id}/maintenance` with exactly one of:

| Request | Meaning |
| --- | --- |
| `{"starts_at":"2026-12-20T23:00:00+09:00"}` | Schedule maintenance at that instant; stored as `2026-12-20T14:00:00Z`. |
| `{"starts_at":null}` | Clear active or scheduled manual maintenance. |
| `{"enabled":true}` | Convenience form: set the start to PV's current time. |
| `{"enabled":false}` | Convenience form: clear the start. |

Dates must include time and timezone (RFC3339, optionally fractional seconds). Date-only values and timestamps without a timezone are invalid. Past timestamps are accepted and activate immediately. At or after the start, maintenance continues indefinitely until explicitly cleared. There is no end timestamp or automatic expiry. Replacing an active start with a future timestamp releases the current manual maintenance until the new start; it does not extend the current maintenance period.

Server views include **`manual_maintenance_active`** next to `client_state`, computed using PV's clock. This is read-only, not an independent stored flag. A future start remains visible even when currently inactive. Effective client state, catalog projection and account entry checks evaluate it at request time, so activation requires no timer job and survives restarts. Existing client screens see the new state when refreshed; the API does not push a refresh, stop game processes or disconnect active gameplay automatically.

Health maintenance remains independent: unhealthy/unknown health can require maintenance even before a manual scheduled start. A healthy response cannot clear the start timestamp, and clearing/rescheduling manual maintenance cannot clear failed/unknown health. Recommendation and display ordering are unchanged. The same owner/PV permissions, revisions and idempotency apply. Natara must collect an explicit timezone (or apply a clearly selected user timezone), resolve its offset for the scheduled date including any daylight-saving rules, show the resolved instant, and never silently assume the PV host's local timezone.

New uses:

```json
{"enabled":true,"expiration_mode":"default"}
```

| Mode | Meaning |
| --- | --- |
| Omitted or `none` | No expiration, even if a platform default exists. |
| `default` | Use the PV Owner's configured default at grant time; null default means no expiration. |
| `at` | Require `expires_at`, a future RFC3339 timestamp. |

For example `{"enabled":true,"expiration_mode":"at","expires_at":"2027-01-01T00:00:00Z"}`. Clear with `{"enabled":false}`. Existing grants are unaffected by later default-duration changes. The timestamp is persisted; effective status expires exactly at it without needing a separate deletion job. Responses can retain the historical timestamp while reporting `new:false`.

Client display precedence is **Maintenance → Crowded → New → Normal**, encoded as 5, 3, 2 and 1 respectively. Health `unknown` is conservatively Maintenance until recovery successes admit the server. Recommendation is separate and emitted as an explicit client option, so it does not suppress New/Crowded. The native state-4 recommendation shortcut is not required for these projections.

## Platform settings

PUT replaces this full object. GET it first, edit the desired fields, and send all fields back with that revision:

```json
{
  "language_order":["en","ja","ko","zh","zh-hant"],
  "server_order":{"en":[1],"ja":[1]},
  "preferred_servers":{"en":1,"ja":1},
  "fallback_server_id":1,
  "default_new_ttl_seconds":2592000,
  "health":{
    "interval_seconds":30,"timeout_seconds":5,
    "failure_threshold":2,"recovery_threshold":2
  }
}
```

At initialization, language/order/preference collections are empty, fallback and default New lifetime are null, and health settings have the approved defaults above. Role bootstrap is separate from these settings. Language groups omitted from `language_order` are appended in lexical order. Servers omitted from a group's explicit order are appended in ascending stable ID order. These deterministic fallbacks do not grant promotional New status.

The client's language group is first, then configured remaining groups, with each server listed once at its earliest eligible group. Exactly one supporting server is implicitly preferred for that language. Otherwise use its explicit preference, then the platform fallback. Unknown/missing language uses configured group order and the platform fallback. With nonempty servers and no resolvable preference, catalog returns `409 preference_required`, rather than letting the client's implicit last-row fallback accidentally make a platform decision. Configure a fallback before publishing multiple alternatives. Health and maintenance never reassign it.

Order/preference references must name enabled servers supporting that language. Duplicate order IDs are invalid. Health interval is 1–86400 seconds; timeout 1–300 seconds and no greater than interval; both thresholds 1–100. Default New lifetime is null or 1–315360000 seconds. Null means unlimited when explicitly granting with mode `default`.

Scheduled maintenance activation, New expiry and routine health updates do not advance configuration revision. Health-policy changes do advance it, reset observed health to unknown and discard late results from the previous policy. Polling begins immediately at process startup; subsequent rounds start after the configured interval following completion of the prior round. A policy change does not interrupt an already scheduled wait; its interval is used on subsequent scheduling. Up to four probes run concurrently. Only HTTPS GET with final status **200** is success. Redirects are not followed. Bodies are discarded with a 1 KiB bound. Requests ask caches for fresh content; configure the health endpoint/CDN to bypass caching and report actual game-service readiness. Cancellation during shutdown does not count as a failed health check.

## Catalog and login integration

The catalog also includes `data.platform_maintenance` when the discovery configuration can be read. This boolean reflects the explicit platform switch independently of individual world status. Absence means unknown. Consumers must check the observation time because the registry revision does not track this switch.

Catalog supplies `app_srv_list`, `app_srv_name_list`, `client_option`, and `recommended_server_id`, inside the normal management `data` envelope. The separate discovery implementation unwraps the lists and option into its `/launcher/GetBaseInfo` response and supplies its other launcher fields. It must pass the actual client language to the catalog API; unknown query keys are rejected. Names unavailable in that language are filled into the native language slot using the server's first supported localization, avoiding blank names. There are no language-group headings in this projection. An empty registry returns empty lists and a null recommendation; discovery must choose its appropriate maintenance behavior rather than assuming that is an operational launcher fixture.

When Natara support is enabled, the registry is authoritative for the existing account service's server routing. A selected enabled, effectively available server supplies `server_url`, `new_res_ver` and a `url_list` entry with key `cdn`. Maintenance/unknown/unhealthy entries are rejected before account creation or OTP rotation, using authenticated result code 3 (forced sign-in). The startup JSON file still supplies application/nickname settings but its static server records are not used in this mode. No automatic import or ID remapping from that file occurs: configure the registry before directing clients to it, and plan IDs deliberately if migrating a prior deployment.

The public GetBaseInfo implementation now consumes this catalog directly inside PV; see [discovery](discovery.md). Resource-pack download acceptance remains separate from this management API. Login purchase counters remain defined defaults. Account denial/error response handling is documented in account-error-behavior.md. Management error responses below are a separate new contract and are not assertions about legacy game callbacks.

## Errors

```json
{"error":{"code":"revision_conflict","message":"Reload the registry revision and review the change"}}
```

| HTTP | Typical codes | Natara action |
| --- | --- | --- |
| 400 | `invalid_json`, `invalid_actor`, `invalid_revision`, `invalid_idempotency_key` | Fix request serialization/identity; do not blindly retry. |
| 403 | `untrusted_service`, `forbidden` | Check service scope or actor role/ownership. |
| 404 | `not_found`, `server_not_found` | Refresh listing; record may be deleted. |
| 409 | `idempotency_conflict`, `resource_version_conflict`, `preferred_server_in_use`, `last_pv_owner`, `preference_required` | Explain conflict and obtain a deliberate correction. |
| 412 | `revision_conflict` | Reload/review before a new mutation. |
| 413 | `request_too_large` | Reduce payload. |
| 415 | `unsupported_media_type` | Use JSON. |
| 422 | `invalid_server`, `invalid_language`, `invalid_localization`, `health_host_not_allowed`, `invalid_owner`, `invalid_role`, `invalid_settings`, `invalid_order`, `invalid_preference`, `invalid_fallback`, `invalid_expiry`, `invalid_health_policy`, `invalid_patch`, `empty_patch`, `invalid_status`, `invalid_maintenance` | Show validation feedback. |
| 428 | `precondition_required` | Read a revision before mutating. |
| 503 | `service_unavailable` | Retry unchanged operation with bounded backoff. |

TLS handshake failures occur before any JSON/HTTP response. Unknown routes or unsupported method/path combinations return 404; unsupported HTTP verbs return 405.

## Operator setup

Use `compose.yaml` plus `compose.natara.yaml`. First update transport's local `devcert` tool: it now issues Natara and discovery development identities in addition to the existing identities. Generate into an **empty** directory; never overwrite a live CA or key just to add a leaf. For production, issue the additional client identities from your controlled PKI instead.

1. Provision the account service certificate/key, Natara client CA bundle and exact identity scopes. Prefer separate client trust roots for adapters and management in production; the development overlay uses one short-lived development CA.
2. Before the first registry startup, set `PV_OWNER_DISCORD_IDS` to comma-separated bootstrap PV-owner snowflakes. This only initializes an empty registry; subsequent API role changes persist and take precedence.
3. Set `HEALTH_ALLOWED_HOSTS` to exact health authorities such as `game-a.example:443,game-b.example:443`. A bare hostname implies port 443. Wildcards are not accepted. This is PV **operator** configuration, not owner-controlled API data.
4. Only when needed, set `HEALTH_ALLOWED_CIDRS` for approved private probe networks. All DNS answers are rechecked at connection time; private, loopback, link-local, metadata and reserved addresses are denied unless explicitly permitted by this operator setting. Probes ignore proxy environment variables. Restrict egress at infrastructure level as well.
5. Start `docker compose -f compose.yaml -f compose.natara.yaml up -d --build`. Attach Natara to the private network; no management host port is published.
6. Use `/me`, elevate server owners, register worlds, configure preferences/order and observe health before publishing discovery.

Additional environment variables:

| Variable | Meaning |
| --- | --- |
| `NATARA_LISTEN_ADDR` | Enables management and registry-backed account routing; empty disables both. Overlay uses `:8091`. |
| `REGISTRY_SQLITE_PATH` | Defaults to `registry.db` beside the account database. |
| `REGISTRY_AUDIT_RETENTION` | Administrative audit history retention, default `8760h` (365 days). Go duration, minimum `1h`; zero and invalid values fail startup. |
| `NATARA_IDENTITIES_FILE` | Required JSON map of exact SPIFFE URI SANs to manage/catalog/validate scopes; validate is only for the private game credential endpoint. |
| `NATARA_CLIENT_CA_FILE` | Required trust bundle for management clients. |
| `NATARA_TLS_CERT_FILE`, `NATARA_TLS_KEY_FILE` | Optional management server identity pair; default to the backend's TLS certificate/key. Certificate SAN must cover the hostname Natara uses. |
| `HEALTH_CA_FILE` | Optional additional probe-server CA trust. |
| `HEALTH_CLIENT_CERT_FILE`, `HEALTH_CLIENT_KEY_FILE` | Optional complete client-identity pair for mTLS health endpoints. Mount these secrets explicitly; the base overlay does not mount them. |

Internal health HTTPS uses the same required hybrid group as other internal TLS. Targets must support it; a TLS negotiation failure counts as a failed probe. A host allowlist permits ownership of the destination name, not arbitrary access to internal networks. Keep CA private keys out of runtime containers.

Registry changes and role decisions are audited atomically to `registry_audit` in SQLite and successful operations are logged to stdout without request bodies. Bootstrap roles are not retroactively added on restart. Back up `registry.db` using a SQLite-aware backup or while stopped, together with the account database and matching account encryption key. The registry contains administrative IDs and configuration, not account credential secrets. Use one PV process per registry database; add another Repository adapter for other storage or scaling requirements.


### Unreleased v1 maintenance-model revision

Server responses now use `maintenance_starts_at` rather than the original `manual_maintenance` boolean. Existing stored true flags are interpreted as an already-active start at `1970-01-01T00:00:00Z` (a migration sentinel, not a claimed historical start); false becomes null. The next registry write persists the timestamp form. Older idempotency receipts can retain their original response schema until their retention ends; use a fresh GET for current views after replay, as required above. No independent boolean remains in the registry model.

## Player-management iteration

See [Player services](player-services.md) for the player API, which shares the authenticated listener but does not use registry If-Match revisions. Server records use `disabled`; PUT `/servers/{id}/disabled` sets an explicit reversible boolean. Authorized managers can list/read disabled records. Registration does not require an email address. Ownership history records Discord IDs and change times. Catalog/discovery excludes disabled servers. Earlier references to deletion in this guide mean disabling a retained registry record.

Owned server records are included in player exports. Account deletion produces immutable `erased: true` server reservations after removing identifying row fields; these differ from ordinary reversible Disabled. Display-name controls, game validation metadata and PV-only privacy operations are described in player-services.md.

Game backends should use the separate [game-server validation guide](game-server-validation.md); their validation-only identities do not require Natara management permissions.

## Notification worker

Chat consumes the independent queue and calls PV for [delivery authorization](natara-notifications.md).


## Signed export delivery

GET players/me/requests/{request_id}/export returns the signed readable package under data, using manage-scoped mTLS identity and Discord owner checks. Save that entire data object as the attachment; see [signature format and verifier](signed-exports.md). The separate signed-export route has been removed (404). A historical unsigned snapshot returns 409 export_signature_unavailable; create a new export. Missing signing configuration prevents new exports (503). No unsigned download or import endpoint exists.

### Administrative audit retention

Successful registry changes record the time, acting Discord ID, action, target
(server ID or role subject), and registry revision. Audit rows do not contain
full request bodies or before-and-after configurations. They are private database
records, with no public audit endpoint; database and backup access must remain
restricted to authorized platform operators.

Audit history survives account/ownership erasure until normal expiry because it
records actions affecting other operators. Cleanup runs at startup and hourly,
without requiring administrative traffic. The default is 365 days, configurable
with `REGISTRY_AUDIT_RETENTION`. Cleanup failures are logged and retried; a stopped
service cannot perform cleanup. SQLite deletion is logical deletion, not immediate
forensic erasure or database compaction. Existing backup copies follow their own
retention schedule. This setting does not govern Chat records, account request
receipts, device aggregates, or Loki logs.

## Service-message workers and review

The [broker guide](service-message-queue.md) covers account work and
[private uploads](service-messages-openapi.json).

## Policy page links

Natara can offer the operator's configured policy pages without synthesizing legal
text or calling public discovery:

| Method | Route | Discovery URL key |
| --- | --- | --- |
| GET | `/internal/natara/v1/policies/terms?language=en` | `rules_service` |
| GET | `/internal/natara/v1/policies/privacy?language=en` | `rules_privacy` |

Both require a verified mTLS identity with `manage` or `catalog` scope. No Discord
actor header, account, platform role, request body, If-Match or idempotency key is
required. Example response:

```json
{"data":{"url":"https://accounts.example.invalid/policies/en/privacy.html","language":"en"}}
```

Use `data.url` for a link/button. With natara-client's wrapper, read `body.data.url`.
The URL is read from `DISCOVERY_FILE` on every request, using the same `{locale}`
substitution as GetBaseInfo; edits take effect without a restart. Static operator
URLs without the placeholder remain unchanged. These reads remain available during
platform maintenance and do not depend on a linked player or game-server catalog.

`language` is optional: `en`, `ko`, `ja`, `zh-CN`, `zh-TW`; native `zh` and
`zh-hant` aliases work too. Empty or unknown values select `en`. The returned
language describes URL selection, not a guarantee of translated document content.
Repeated language values, unknown query keys, malformed query encoding and values
longer than 32 characters return 400. Non-GET methods return 405; untrusted service
identities return 403. Missing/unreadable/invalid configuration, a missing policy
entry or nonempty `param_format` returns 503 `policy_unavailable`. There is no
bundled-template or guessed-host fallback.

Responses are `Cache-Control: no-store`, without registry revision/ETag. These APIs
return links, not page HTML, acceptance receipts or a record of user agreement.
They do not publish or deploy policy documents.


## Operator agreement acceptance

See [operator agreement workflow](operator-agreement.md). Natara retrieves the
versioned agreement at `GET /internal/natara/v1/operator-agreement` and records
explicit current-owner acceptance per server using
`PUT /internal/natara/v1/servers/{id}/operator-agreement`. PV enforces this before
online eligibility; existing worlds are not grandfathered. Full settings updates
must preserve `operator_agreement`. Bot UI and production rollout are separate.


### Least-privilege provisioning

Volunteer membership grants no service access. Authorize individuals only as
needed for their assigned duties and responsibilities. Keep developer, game
operator, platform administrator and bot service permissions distinct. A game
validation identity has only `validate` scope and a pinned server/owner binding;
Natara cannot provision certificates or bypass agreement activation. See
[game credential provisioning](game-server-validation.md).


## World chat destinations

The current registration API accepts optional `chat_urls` on POST and PATCH.
The client sends its shared Transport token to each socket. A PV Owner
can register chat addresses. After registration the world owner can
PATCH individual keys to an exact destination preapproved in PV's
`APPROVED_CHAT_URLS` or clear those keys. Example configuration is
`{"4":{"new_chat":"ws://chat.example.org/social"}}`. Approval is checked on
edits. Removing approval does not clear stored addresses. Clear them
explicitly and revoke service credentials when retiring an endpoint.

Use `new_chat` for social, `guild_chat` for guild and `chat_whole` for global.
Each literal `ws://host[:port][/path]` must fit in 127 ASCII bytes. Omit
unchanged keys or PATCH an individual key to null to disable it. Successful
guest registration and login return all three in `url_list`, including
empty addresses to clear cached values. Do not put these in GetBaseInfo.
A player must reconnect to pick up changes. A plain upgrade exposes the
token even when application messages are encrypted.

## World-specific page links

Owners can register, read and PATCH the five optional `web_links` destinations
through the existing server endpoints. Nested null clears a link; omitted keys
are preserved. Customer service falls back to PV support. See the complete
[Natara workflow and login projection](world-web-links.md). Platform policy and
account-page URLs remain outside these owner overrides.


## Profile country and supply times

Direct guests and linked players to **My Info → Account Information** in
the game for profile flags. Natara has no country editor. For **Supply time**,
use GET and PUT on `/players/me/time-zone` with the private `manage` scope.
Require confirmation in the player's DM before writing.
See [controls and examples](natara-profile-country.md).

## Preferred world

Use private mTLS `manage` and the caller's `X-Discord-User-ID`. This setting
belongs to the linked player. Never accept an actor or PVID from message text.

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/internal/natara/v1/players/me/preferred-world` | Read the stored choice |
| PUT | `/internal/natara/v1/players/me/preferred-world` | Replace or clear the choice |

Send JSON `{"server_id":4}` to choose stable world 4 or `{"server_id":null}`
to restore Automatic. Require an Idempotency-Key for PUT. Reuse it only
with the original payload on retry. Both return HTTP 200 with
`{"data":{"server_id":4}}` or the equivalent null result. A replay returns
the original receipt. Read again for current state.

Only currently available worlds may be newly selected. Show localized names
from the catalog and offer Automatic even when the saved world disappears.
Expect 404 not_linked, 409 world_unavailable or idempotency_conflict, and
422 invalid_world_preference for invalid choices such as zero. The setting
is exported as preferred_world_id and removed with the linked account.
Saving changes no active session, OTP, discovery response or visit count.
See [automatic login resolution](discovery.md#saved-accounts-and-automatic-login).

## Native game notification preferences

The native GetOption/SetOption APIs and Natara GET/PATCH
`/internal/natara/v1/players/me/game-notifications` share account-bound storage.
Guests can save choices; Natara edits only the linked actor's own preferences.
Chat can deliver opted-in DMs. World mute suppresses gameplay and maintenance for one world. Global mute covers all private notifications including suspension notices. See [notification controls](game-notification-preferences.md). Push-token registration stays unpublished.
See [the schema, option IDs and integration workflow](game-notification-preferences.md).
Existing `/players/me/notifications` account-alert settings remain separate.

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

## Platform Manda eligibility

Only a PV owner can call `PUT /servers/{id}/platform-manda` with
`{"enabled":true}` or `{"enabled":false}` under the normal revision and
idempotency rules. The field `supports_platform_manda` defaults to false.
Ownership transfer clears this permission. Export and erasure capabilities
survive transfer. This is a future eligibility flag only. Keep it off for
Fixture World. There is no paid balance, checkout or spending operation.

## World mail

In a DM, use /servers → List worlds → Details → Send game mail. Only the
current owner of an enabled world with an accepted agreement can send.
The sender is the owner's linked, active PV player with a confirmed name.
Natara provides the controls and never chooses a sender ID.

POST `/internal/natara/v1/players/me/world-mail` with the same management
identity, actor header and idempotency key requirements as world supplies.

```json
{"server_id":4,"audience":"player","nickname":"MoonRider","content":"Thanks for testing!"}
```

- `player` requires one exact nickname under PV's normal comparison rules
  and a visit to that world. `all` covers players who visited by the start.
- `login` requires a future exclusive `ends_at`. Only new PV logins to this
  world during the window qualify. Repeated logins deliver at most once.
- All modes allow a future `starts_at`. Times are Unix seconds. Omit the
  start for immediate processing. The end controls eligibility only.
- Plain text supports line breaks, up to 2,000 UTF-16 units in PV or 1,950
  in the modal. Angle brackets and other control characters are rejected.
  Send Fuel or Free Manda separately through supplies.
- Show the returned `data.sender`, `data.content`, audience and schedule
  before sending the same request with `confirm` set to `data.confirm`.
  The confirmation binds the sender, resolved recipient, content and timing.
  Preserve the submission key on retries. A submitted job ID acknowledges
  scheduling only. No read receipts or recipient lists are returned.

See [mail storage and delivery](mail.md) for worker behavior.

## World supplies

In a private DM use /servers → List worlds → Details → Send supplies.
Only the current registered owner of an enabled world with an accepted
agreement can submit. A PV owner with a different Discord ID cannot override it.

POST /internal/natara/v1/players/me/world-supplies through the management
identity with the acting owner and an Idempotency-Key.

~~~json
{"server_id":4,"audience":"player","nickname":"Example","fuel":45,"free_manda":20}
~~~

To list available inventory, POST `{"server_id":4,"audience":"catalog"}`
to the same endpoint. The owner receives `data.items`, a map of world item IDs
to display names. This does not queue a distribution. Fuel and Manda have
dedicated fields. Include up to 20 other exact IDs in `items`, each with
quantity 1–100000. The preview binds the quantities and IDs across confirmation.

~~~json
{"server_id":4,"audience":"all","items":{"GC2":3,"AIRSHIP_TICKET":10},"fuel":500,"free_manda":25}
~~~

For everyone use audience "all" and omit nickname. Use "login" without
nickname for a login event. Times are UTC Unix seconds. Omit starts_at
for immediate availability or set a future opening for any audience.
For "all", optional ends_at is a shared exclusive claim deadline that
overrides the default period. Only saves existing at opening qualify.
For "login", ends_at is required and closes enrollment only. For "player",
omit ends_at. Any deadline must be in the future and after the start.
Natara accepts RFC 3339 timestamps with an explicit offset and shows
the preview in Discord local time. An optional message replaces the
default "World supplies" title. Use up to 48 printable characters on one
line, without angle brackets, percent signs or surrounding spaces.

~~~json
{"server_id":4,"audience":"login","starts_at":1893456000,"ends_at":1894060800,"fuel":100,"message":"Happy New Year!"}
~~~

Each amount is a whole
number from 0 to 100000 and at least one must be positive. The first response
contains data.confirm. Show the world, audience, schedule, title, claim_seconds and per-player amounts.
After explicit confirmation repeat the POST with that value in confirm and
a fresh key. Preserve this second key for any transport retry. PV resolves
the name again and checks the same account, world, quantities and owner.
A 409 needs a new preview. A 503 may mean submission is uncertain.

A successful submission returns data.job_id and data.state "submitted".
The worker must install the offer within five minutes. The world sets
claim_seconds (default seven days) unless a shared deadline overrides it. The clock starts at the distribution
opening for ordinary offers or at each player's first qualifying lobby
entry for an event. The player claims once in the Supply Inbox. There is no recall.
The world needs a matching owner and summary_url in MAIL_GRANTS_FILE,
the PV queue producer and a configured supply-world-<id> consumer.
