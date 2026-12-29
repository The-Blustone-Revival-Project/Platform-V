# Resolving player identity and world context

This guide is for game-server developers and the PV operator provisioning their access. The implemented authority endpoint is:

```text
POST https://accounts:8091/internal/accounts/v1/resolve-player-context
```

`accounts` is the example Docker DNS name; the operator supplies the actual reachable HTTPS origin. This is an internal server-to-server API, separate from the mobile client's encrypted PV transport. Do not add it to the public transport route catalog. The [OpenAPI contract](natara-openapi.json) includes this route.

## 1. PV operator setup

Enable the existing Natara registry and optional player services using [the deployment guide](player-services.md). In the current implementation, `PLAYER_FEATURES=true` wires the validation endpoint onto the Natara listener; enabling only the registry does not install it. The standard listener is `NATARA_LISTEN_ADDR=:8091`.

The relevant PV settings are:

| Setting | Purpose |
| --- | --- |
| `NATARA_TLS_CERT_FILE`, `NATARA_TLS_KEY_FILE` | PV's server certificate and key; default to `TLS_CERT_FILE`/`TLS_KEY_FILE`. The certificate must cover the hostname used by games. |
| `NATARA_CLIENT_CA_FILE` | PEM CA bundle that PV trusts for incoming client certificates. |
| `NATARA_IDENTITIES_FILE` | Exact verified certificate URI SANs and permitted service scopes. |
| `GAME_VALIDATOR_IDENTITIES_FILE` | Exact game URI SAN bindings to server IDs and accepting owner IDs; absent/empty denies every game validator. |

Issue a **separate client identity for each game service/partner**, for example `spiffe://blustone.local/game/classic`. Add only its required scope while retaining existing entries:

```json
{
  "spiffe://blustone.local/natara": ["manage", "catalog"],
  "spiffe://blustone.local/discovery": ["catalog"],
  "spiffe://blustone.local/game/classic": ["validate"]
}
```

`validate` is necessary but does not activate a game identity by itself. It grants
no management or catalog access. `manage`/`catalog` do not implicitly grant
validation. No game identity is authorized in the default files. Restart PV after
editing the CA bundle, server certificate or either identity file; these are
startup-loaded settings. Agreement acceptance is checked live without a restart.

The separate operator-controlled binding file contains, for example:

```json
{
  "spiffe://blustone.local/game/classic": {
    "server_id": 4,
    "owner_discord_id": "123456789012345678"
  }
}
```

Use the actual numeric registry ID and canonical Discord owner ID. Each identity
must have only the `validate` scope, not additional administrative scopes. Natara
cannot provision these bindings or approve its own certificate access. See the
[operator agreement workflow](operator-agreement.md) for the acceptance API.

Before activation, the platform operator checks the partner arrangements, issues
a distinct identity and provisions its binding. Even if provisioned early, the
certificate cannot establish mTLS until that server's current owner accepts the
current agreement. Every validation request checks again, including requests on
existing keep-alive connections. Missing configuration, a registry outage, an
unaccepted/changed agreement, a disabled/erased server, revoked owner role or
pending owner deletion fails closed. Probe failures and scheduled maintenance do
not deactivate this certificate, so transient health incidents do not revoke
credential checks for an ongoing game.

On ownership transfer, revoke the former identity and issue a fresh key and URI
for the new owner. Do not repoint the old owner's URI to the new owner in the
binding file. The pinned owner prevents the former owner's certificate reviving
when the new owner accepts. Routine certificate renewal for the same owner may
retain its authorized URI. An unbound or ambiguously identified certificate is
never accepted merely because its CA is trusted.

New connections fail at TLS when the game identity is inactive; an already-open
connection receives HTTP 403 `validator_inactive` on its next validation request.
A registry failure on an existing connection returns HTTP 503 without checking
the supplied player credentials or returning profile information. Do not treat
these failures as an invalid player password; stop protected operations and ask
the PV operator to resolve service authorization.

Use direct private connectivity or TLS passthrough to PV. An HTTP reverse proxy that terminates the game's TLS and forwards certificate headers does not preserve the authenticated client identity this handler checks. Never publish the decoded account backend or management API as unauthenticated public HTTP.

## 2. Certificate provisioning and configuration

The game operator should generate its private key locally and provide a CSR to the PV operator or their certificate authority. The PV operator approves the identity and issues a client certificate from a CA in `NATARA_CLIENT_CA_FILE`.

The issued client certificate needs:

- A valid lifetime and matching private key.
- Client Authentication extended key usage (`clientAuth`) and digital-signature key usage.
- An approved **URI Subject Alternative Name**, such as `spiffe://blustone.local/game/classic`, exactly matching the allowlist entry. A Common Name alone does not grant access.
- A certificate chain verifiable by PV's configured client CA bundle. Supply intermediate certificates with the client leaf certificate when applicable.

The game deployment receives four things:

| Item | Example |
| --- | --- |
| Validation origin | `https://accounts:8091` |
| PV **server** CA trust bundle | `/run/secrets/pv-server-ca.pem` |
| Game client leaf + intermediates, PEM | `/run/secrets/game-client-chain.pem` |
| Matching game private key, PEM | `/run/secrets/game-client-key.pem` |

The server CA bundle and incoming client CA bundle may be different. The game must validate PV's server chain **and hostname**, while PV validates the game's chain and URI identity. Mount keys read-only as deployment secrets, limit access to the game process, and keep them out of source control/images/logs. Do not distribute the CA private key, a Natara management key or PV's server private key to games.

PV currently requires **TLS 1.3 with the sole hybrid key-exchange group `SecP384r1MLKEM1024`**. This key-exchange requirement is separate from certificate signing; certificates use conventional X.509 authentication. A TLS stack supporting ordinary TLS 1.3 may still lack this group. Do not disable certificate verification or downgrade PV to work around a handshake failure. The project's tested Go toolchain supports this group; the reference client configures it explicitly.

For renewal, issue a new leaf/key with the intended URI and trust chain, install them in the game deployment and recreate its HTTP client/process so the new files are loaded. Test before the old certificate expires. Removing a URI from the allowlist and restarting PV revokes that identity's access. The implementation does not provide certificate-serial CRL/OCSP revocation: a replacement certificate with the **same URI** does not itself invalidate the old one. For a compromised key, issue a new URI/key, authorize the new URI and remove the compromised URI, then restart PV.

## 3. Calling the endpoint

Send a JSON object with exactly these properties:

```http
POST /internal/accounts/v1/resolve-player-context HTTP/1.1
Content-Type: application/json
```

```json
{"pvid":123456789,"otp":"<current OTP received from the game client>"}
```

`pvid` is a positive uint32 JSON number. `otp` is a nonempty string, at most 255 bytes; preserve the credential exactly. The body limit is 16 KiB. Duplicate/unknown JSON properties, query strings and form-encoded input are rejected. Do not substitute `vs_token`, `PV-AccessToken` or a Discord token. No Discord actor, `If-Match`, idempotency key, PV signature or encryption envelope is needed: mTLS authenticates the game service, and PVID/OTP authenticates the player.

HTTP 200 returns the verified identity and current world data together. Check both PVID values and the world ID before using the result.

```json
{
  "valid": true,
  "pvid": 123456789,
  "display_name": "Player-selected display name",
  "profile_url": "https://accounts.example.org/profiles/opaque-version.png",
  "world_context": {
    "pvid": 123456789,
    "world_id": 4,
    "vip_exp": 0,
    "platform_manda_allowed": false,
    "friend_vip": {}
  }
}
```

Accept only a successful, well-formed response with `valid: true` and the same PVID you submitted. The display name is the Natara override when set, otherwise the latest Discord display name observed by PV; unlinked guests use their PV nickname. Names are presentation data, not unique identity or authorization keys. `profile_url` is PV's versioned image URL, or an empty string for the default/no custom photo. A changed filename indicates a replacement; do not derive URLs from Discord IDs. Your game remains responsible for its own world permissions, inventory ownership, rules and any character nickname policy.

## 4. Validation failures and retries

| Outcome | Meaning | Game-server action |
| --- | --- | --- |
| 200, valid true, matching PVID | Current credential accepted. | Continue this operation and use returned identity metadata. |
| 401, `{"valid":false}` | Invalid, expired, superseded, revoked, frozen or deleted credential. The cause is deliberately not distinguished. | Reject the operation before changing game data; discard cached authorization and require fresh PV account login/OTP. Do not keep retrying the same OTP. |
| 403, `{"error":"validation_scope_required"}` | Verified service certificate lacks `validate` permission. | Treat as deployment/authorization failure, alert operators; do not tell the player their password is wrong. |
| 400, `{"error":"invalid_request"}` | Invalid content type, JSON, fields or credential bounds. | Fix the calling code; do not retry the same malformed request in a loop. |
| 405 with `Allow: POST` | Wrong method. | Use POST. |
| 404 | Wrong path/listener or optional player feature not enabled. | Check endpoint/configuration; do not authorize from a stale result. |
| 503, `{"error":"service_unavailable"}` | Authority/storage unavailable. | Fail closed for the protected operation and return a temporary service error. Bounded retry may be appropriate. This is not proof the player's credential is invalid. |
| TLS error, connection failure, timeout, non-JSON or malformed success | No trustworthy validation decision was obtained. | Do not authorize or fall back to an old successful check. Diagnose trust/hostname/key/expiry/group/connectivity, and use a temporary-failure path. |

Set a bounded overall timeout appropriate to gameplay; five seconds is a reasonable initial configurable budget for a direct internal call. Retry only transient availability/connection failures, with limited attempts and backoff within that operation's deadline. Validation itself does not rotate credentials or mutate gameplay, so repeating the validation call is safe. Do not automatically repeat a gameplay mutation merely because validation or its surrounding response was uncertain; use the game's own transaction/replay policy.

These HTTP statuses are **internal**. Do not forward this JSON/HTTP status unchanged to the mobile app. Translate through the game's documented authenticated response format and the transport layer. The project's established account-invalid recovery policy uses `result_code: 3`; callback behavior must still be accepted for the particular game operation. A PV outage should follow a temporary-service-error path rather than falsely declaring the account invalid. Do not manufacture a universally null `ret_data` if that operation's callback expects structured fields.

### Combined validation and equipment promotion

Use `POST /internal/accounts/v1/resolve-player-context` for every protected operation. PV checks the credential and reads the player's data in one transaction. By default, `friend_vip` maps the PVID of each accepted friend who visited this world to their VIP experience. Set `omit_friends: true` to skip that lookup and omit the map. The other fields remain present. Check `world-ready` for the expected world ID and `validation_version: 3` before admitting players.

The only supported missing-OTP request is the stock equipment promotion. After verifying the adapter certificate, copy the 64-character lower-case hex `X-Blustone-Session` into the private request's `session` property. Never read a binding from a client form.

```json
{
  "pvid": 42,
  "operation": "/card_handler/RankUpEquipment",
  "session": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
  "omit_friends": true
}
```

This example uses a fictional alias. Supply exactly one proof. An explicit empty, null, invalid or duplicated OTP must fail. Never retry a failed OTP as a session request. The client-facing game handler must enforce the exact path, object ownership and upgrade rules. PV relies on the authenticated world to report the operation correctly. It cannot observe a partner's internal execution. Return client code 3 on credential denial. Treat malformed private requests, inactive validator certificates, missing required context and unavailable PV as integration errors. Do not mutate gameplay state on any of those failures.

## 5. When to validate and cache policy

Validate at game entry and before protected operations that rely on account authorization. A login rotates the OTP within the [configured exclusivity scope](game-sessions.md). Freeze, credential revocation and account deletion invalidate sessions across every game. A game that validates only at initial entry can continue trusting a revoked OTP indefinitely.

Responses carry `Cache-Control: no-store`. This iteration defines no successful-validation cache/lease or push revocation protocol. Do not reuse an old successful result to authorize later operations, especially during an outage. Retaining a display name/photo for UI presentation is distinct from retaining authorization; refresh that metadata from successful checks. A check establishes credential validity at that instant, not an atomic transaction spanning PV and the game database.

## 6. Reference client and diagnostics

`cmd/natara-client` can also call this exact validation route despite its historical name. Build with the project's Go toolchain, use a **game validation certificate**, and write the request JSON to the subprocess's stdin:

```text
natara-client -base-url https://accounts:8091   -ca-file /run/secrets/pv-server-ca.pem   -cert-file /run/secrets/game-client-chain.pem   -key-file /run/secrets/game-client-key.pem   -method POST -path /internal/accounts/v1/resolve-player-context
```

Supply no `-actor` or `-revision`. Invoke it with an argument array and stdin from the application; do not place an actual OTP in command arguments or a shell command. A persistent in-process Go HTTP client is preferable for routine gameplay; the helper is useful for other runtimes and integration checks.

**The helper returns a wrapper**, for example:

```json
{"status":200,"etag":"","idempotency_replayed":false,"body":{"valid":true,"pvid":123456789,"display_name":"Example","profile_url":""}}
```

Its exit code is nonzero for connection/configuration/response-format errors. A valid HTTP **401/403/503 JSON response can still have process exit code zero**. Inspect `status` and `body`; process success alone is never player authorization. Direct HTTP callers receive the unwrapped response described above.

Log timing, HTTP status, operation correlation and sanitized error categories. Do not log OTPs, credential request bodies, private keys or provider credentials. Existing service/server logs remain governed by their retention policy; a player-row deletion does not bypass that policy.

Before deployment, verify: valid credential gives matching PVID/name/photo; wrong and superseded OTPs fail; freeze/revocation/deletion fail; a non-validation certificate is refused; wrong server hostname/CA and expired certificates fail; authority outages do not allow a mutation; and name/photo changes appear on subsequent successful validation. See [validation evidence](validation.md) for checks already run against the PV implementation.

## Account erasure messages

Each world consumes account-delete-world-ID and export-world-ID on the
[independent broker](service-message-queue.md). Validation permissions do not
grant queue access. Upload exports separately to PV using the subscribed
world certificate. Acknowledge deletion only after durable cleanup.

### World mail

An admitted validator may submit [world mail](mail.md) over the private listener. Inventory redemption uses a separate, operator-configured reverse mTLS connection. Credential checks never grant items.

## World integration

Use the same private validator certificate, active operator agreement and JSON
POST conventions for these paths. Bind it to exactly one registered world.
The OTP must name that world. A missing or different selection fails with 401.

| Path under `/internal/accounts/v1/` | Request | Response |
| --- | --- | --- |
| `world-ready` | `{}` | `{"world_id":1,"validation_version":3}` after authorization and database check |
| `resolve-player-context` | `{"pvid":42,"otp":"example"}` | Verified identity and `world_context` in the [combined response](#combined-validation-and-equipment-promotion). |

Make a single request per protected action. Reject mismatches and service failures before mutating
a save. The friend map contains accepted friends with a visit to this world.
Omit friends with no local save from gameplay results. Keep the global
relationship. Read VIP from PV. There is no game-authorized VIP write API.

For each participating world add `summary_url` beside `url` in the
[mail destination file](mail.md). Use the same trusted HTTPS host and port
and a distinct path. PV sends `{"world_id":1,"pvid":42}` with its client
certificate. Return `{"world_id":1,"pvid":42,"exists":true,"free_manda":83,"area10":false}`.
Return exists false, zero and false for an absent save. Return a failure for
a storage error. Never create a save during this read.

PV checks the login credential before the callback and again before rotating
the OTP. On configured callback failure it returns code 14. The native login
field `action_benefit_quantity` reflects the selected world's free Manda.
Fresh guests and worlds without this callback start with a zero display.
Only World applies gameplay spending. Always return the updated local balance.
Paid `iap_quantity` remains zero. `PLATFORM_MANDA_ENABLED` defaults to false.
The context flag requires both this switch and the PV owner's world grant.
Neither grants money. The integrated product catalog is empty.

## Profile flag and Activity Supply

The validated `world_context` includes `country_code` for the public flag
(empty when unset). The optional `activity_clock` contains
`offset_seconds` and five `boundaries_utc` Unix seconds for today's local
08:00, 12:00, 16:00, 20:00 and the next midnight. Use the current
context for every claim. A clock can expire between validation and a
write. Refresh expired context instead of granting against a different day.

When absent, use the world's default schedule. Fixture World uses UTC.
Shift only the native `local_time` gauge by the offset. Keep refresh
deadlines and server timestamps in UTC. Compare actual server time with
each half-open interval. Keep claim receipts through clock changes, even
when a calendar date repeats. The daily sign-in calendar is independent.
The world receives no IP address, named time zone or choice of mode.

## Village profile lookup

For `/world/GetUserDetail`, include `profile_ids` (up to 50 PVIDs) with the
usual credential in `resolve-player-context`. Set `omit_friends` to true.
For a nonempty request, `world_context.profile_vip` maps approved player IDs
to VIP experience. `synthetic_profiles` lists unblocked synthetic IDs for
explicitly enabled local roster projections. Keep both separate from
`friend_vip`. A public lookup grants no friend-only actions. Return only
requested, approved peers with a current local save and representative
hunter. An account visit survives a world reset.

For suggestions PV calls the existing owner-authorized mTLS `summary_url`
with a batch instead of a single PVID. The request accepts 1 to 100 IDs.
For example, a reset player 43 is absent from the response below.

```json
{"world_id":4,"candidate_ids":[42,43]}
```

```json
{"world_id":4,"eligible_ids":[42]}
```

Return an empty array when none qualify. Never create a save during this
read. PV allows two seconds and ignores unrequested IDs. A callback must
not call PV recursively. Client-facing routes remain unchanged.

## Daily Veteran XP

After checking the calendar and inventory for a daily sign-in claim, send
`POST /internal/accounts/v1/daily-veteran` with the same world mTLS identity,
JSON fields `pvid`, `otp` and `reward_day` (YYYY-MM-DD, the local date of the most recent 08:00 reset, using the PV activity clock or UTC when unset). Equipment session proofs
are ineligible. PV checks the active world and OTP again. It accepts no amount
or world ID from the caller.

Omit `source` for daily sign-in. After validating completion of the daily
goals bonus, send the same request with `"source":"goals"`. Choose the
source from the validated transaction on the server. Each source grants
20 XP once per account per local reward day across all participating worlds, for
a combined maximum of 40 XP. PV tracks the latest credited day for each
source separately. Deploy PV first. During rollout the old sign-in request can still echo `utc_day` for freshness. PV computes both credit dates from its own clock and never reopens an earlier date.

On HTTP 200, use the returned `{"prev":40,"cur":60}` balance pair for
`ret_data.reward.user.vip_exp`. If already credited, the balances are equal.
The local calendar items can still be claimed. Reject stale days (409),
invalid credentials (401), unauthorized worlds (403) and malformed input
(400). On a timeout or service failure, roll back local items and retry
the same day's claim. If PV committed first, retrying returns the current
balance without another 20 XP. Never move a delayed request to a new date.
World resets preserve both daily markers and the balance. PV deletes all three with the account.
