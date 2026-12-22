# Service-message queue

Implemented in Platform-V; not deployed by this change. Chat and game-service
consumers are separate integrations. The off-VM deletion journal and restore
replay are not implemented here.

## Shared engine, isolated audiences

PV uses one lease/retry engine for existing player notices and new service
messages. The old `notifications-v1` encrypted document, IDs, field names,
preferences, outstanding leases and five-minute expiry remain unchanged. New
service deliveries use a separate `service-messages-v1` encrypted document in the
same accounts SQLite database. Both commit through the existing transaction and
storage adapters; no broker, container or dependency was added.

This is shared infrastructure, not a shared mailbox. User notice preferences and
five-minute expiry never suppress or expire deletion tasks. Existing notification
consumers need no changes. A notifications, management or validation permission
alone does not authorize service-message access.

## Configuration

Enable `PLAYER_FEATURES` and its existing private registry listener first. Set
`SERVICE_MESSAGES_CONFIG_FILE` to an operator-controlled JSON file, for example
`/config/service-messages.json`, based on
[the example](../config/service-messages.example.json). The default is unset:
service-task production is off, and the private worker API denies access.
Enabling an empty configuration records missing destinations as blocked work.
It does not retroactively discover or notify services for old deletion requests.

| Setting | Default | Constraints |
| --- | --- | --- |
| `SERVICE_MESSAGES_CONFIG_FILE` | unset | Exact URI SAN to stable recipient mappings, independent of other scopes. |
| `SERVICE_MESSAGE_LEASE` | `2m` | Whole seconds, 5 seconds to 15 minutes. |
| `SERVICE_MESSAGE_RETENTION` | `720h` | Completed/cancelled delivery retention; whole seconds, 1 hour to 365 days. |

Restart PV after changing subscriptions or durations. Invalid configuration fails
startup. An empty identity map can revoke all workers without losing outstanding
work. Completed/cancelled cleanup continues even when service messaging is disabled.

```json
{
  "identities": {
    "spiffe://blustone.local/natara": "chat",
    "spiffe://blustone.local/game/classic": "classic"
  },
  "services": {
    "chat": {"kind":"chat", "app_code":"_SR", "server_ids":[]},
    "classic": {"kind":"game", "app_code":"_SR", "server_ids":[4]}
  }
}
```

The app code must match this PV installation. At most one Chat recipient and one
game recipient per server ID are accepted. A game subscription has exactly one
server ID, making a PVID-only payload unambiguous. Multiple workers/certificates
may map to the same recipient. Separate worlds need separate subscription
identities even if their worker processes share infrastructure. A certificate
containing SANs mapped to different recipients is rejected. Operators approve
subscriptions; server owners cannot grant themselves queue access.

Use the same private HTTPS/mTLS listener and trust setup as
[credential validation](game-server-validation.md). An existing validation
certificate can be explicitly subscribed, but its `validate` scope alone is
insufficient. Never route these APIs through public Transport or grant workers
backup-container access. The reference `natara-client` bridge now allows these
worker paths without an actor, revision or idempotency header.

## Messages and transactional production

All current deletion entry points share the producer: Natara, native Unregister
and authenticated My Info. Before credentials, Discord linkage or visit history
are removed, PV persists recipient-specific deliveries in that same transaction.
An enqueue failure rolls back erasure. Existing deletion request idempotency
applies; tasks have different opaque IDs for each recipient.

- `player.erasure_requested.v1` has only `payload.pvid` as a decimal string.
- `discord_user.erasure_requested.v1` has only `payload.discord_user_id` as a string.

Neither message contains the other audience's identifier, a global request ID,
credentials, profile, nickname, reason, other destinations or internal worker
metadata. Game recipients are selected from recorded visits, including visits to
now-disabled or removed server listings. Incomplete history creates a blocked
`coverage_incomplete` marker; PV never broadcasts a PVID to unvisited partners.
An unconfigured visited game or linked Chat destination creates a
`recipient_unconfigured` blocked task. Guests without a Discord link produce no
invented Chat identity. Unknown guest Chat history needs separate verification.

A Chat task applies to personal data under that Discord identity through the
message's `created_at` cutoff. Consumers must avoid erasing newer unrelated
activity if the user returns or creates a new account while delivery is delayed.
Enable Chat dispatch only with corresponding player-facing scope communication.
PV does not delete Discord's own messages or independent providers' copies.

## Private worker API

All three endpoints require POST JSON, a verified mTLS chain and an explicitly
mapped certificate identity. Body limit is 16 KiB. Duplicate/unknown properties,
query parameters and invalid limits are rejected. Responses are direct JSON,
not the native encrypted client envelope. See
[the OpenAPI contract](service-messages-openapi.json).

`POST /internal/services/v1/messages/claim`:

```json
{"limit":20}
```

Default 20, maximum 100; an idle queue returns `{"data":[]}`. PV chooses eligible
deliveries for the certificate's recipient. Example game response:

```json
{
  "data": [{
    "id": "<43-character opaque delivery ID>",
    "type": "player.erasure_requested.v1",
    "created_at": "2027-01-01T12:00:00Z",
    "payload": {"pvid":"2143556402"},
    "lease_until": "2027-01-01T12:02:00Z",
    "lease_token": "<43-character opaque token>"
  }]
}
```

Chat receives the other type and `{"discord_user_id":"123456789012345678"}`.
IDs/tokens are URL-safe strings; only token hashes are persisted. Competing workers
cannot simultaneously claim the same delivery. Expired leases are reclaimed with
new tokens. Poll modestly, such as every five seconds while idle, and claim only
what the worker can process within its leases.

`POST /internal/services/v1/messages/ack`:

```json
{"id":"<delivery ID>","lease_token":"<current token>","outcome":"completed"}
```

| Outcome | Meaning |
| --- | --- |
| `completed` | Authorized erasure durably finished, or the subject was already absent. Never means merely accepted or scheduled. |
| `retry` | Temporary failure. Optional integer `retry_after_seconds` 0–86400. PV applies at least its jittered exponential backoff. |
| `blocked` | Operator review needed. Required `reason`: `manual_review_required`, `retained_evidence` or `unsupported_scope`. No arbitrary text. |

Success is `{"acknowledged":true}`. The same terminal acknowledgement with the
same service/token/outcome is idempotent; a changed blocked reason conflicts.
Retry releases the lease. Pending/blocked jobs have no silent TTL. Late/stale
leases return 409; unknown and cross-recipient IDs both return 404. Missing
subscriptions return 403; queue failure returns 503. Malformed input returns
400/413/415. Data rows are not included in error responses.

`POST /internal/services/v1/messages/renew`:

```json
{"id":"<delivery ID>","lease_token":"<current token>"}
```

Returns `{"lease_until":"<RFC3339 timestamp>"}` using the configured lease from
now. Renew before expiry. Expired leases cannot be revived. Subscription authority
is checked for every request, so revoked workers cannot renew or acknowledge.
A known successful erasure whose acknowledgement was lost should retry its ack,
not restart destructive work unnecessarily.

Delivery is at least once. Consumers need durable task state keyed by delivery ID
and idempotent erasure. Worker failure after deletion and before ack may redeliver.
A new certificate mapped to the same stable recipient can recover its work.

## Review, progress and retention

PV owners can review without downloading subjects:

- `POST /internal/natara/v1/service-messages/list` with `{"limit":20,"after":""}`.
  Returns metadata in `data` and an optional nonempty `next` cursor to use as
  `after`. Default 20, maximum 100, sorted by opaque delivery ID.
- `POST /internal/natara/v1/service-messages/resolve` with
  `{"id":"<delivery ID>","action":"resume"}` rebinds a blocked/pending task to
  the current configured recipient for its already-recorded subject/scope.
- Explicit cancellation uses `action:"cancel"` and one of
  `reason:"recipient_retired"`, `"request_withdrawn"`, `"manual_resolution"`.
  Cancelled means cancelled, not completed erasure. Coverage gaps cannot be resumed
  into a broadcast; they require independent review and explicit cancellation.

These routes require the existing management certificate permission, exactly one
`X-Discord-User-ID` and the PV Owner role. They do not require registry If-Match
or Idempotency-Key. Active leases, completed jobs and contradictory terminal
changes reject resolution with 409. Repeating the same cancellation is idempotent.
No raw PVID, Discord subject or payload is returned by the list endpoint.
Reviewer identity/time is retained privately with the task under that task's retention schedule.

Deletion request status now has an additive `service_messages` array containing
`audience`, optional `server_id`, `status` and optional reason. `pv_status` still
means PV cleanup only. `external` remains the retired empty legacy field; it must
not be interpreted as evidence of game completion. Natara's existing authenticated
request-status API continues to work for the verified Discord request owner after
unlinking. Guest/browser status access after session deletion is still deferred;
do not preserve login credentials just to display progress.

Completed and explicitly cancelled payloads are purged at startup and hourly after
`SERVICE_MESSAGE_RETENTION`. Pending/leased/blocked jobs survive ordinary account
request and notification cleanup. Review blocked jobs rather than let them grow
forever. Queue records and local databases follow the existing snapshot backup
schedule. Startup/hourly retention does not constitute forensic disk erasure.
Hourly `service_message_summary` logs contain pending/blocked counts and oldest
outstanding age, not account identifiers. Worker request logs contain status,
count, duration and outcome only. No new external analytics service is required.

## Boundaries and verification

No Chat/game consumer is implemented in this repository. Until recipients are
configured and consumers acknowledge work, PV must not claim their data is erased.
Harassment/security evidence exceptions must be reviewed and represented honestly;
workers must not acknowledge full completion while silently retaining such data.
Original policy drafts remain undeployed.

The off-VM deletion journal and tested restore reconciliation remain separate,
unimplemented work. This local transactional queue survives a process restart,
but cannot independently survive loss of the VM or rollback to an older backup.
Do not describe it as a completed disaster-recovery safeguard.

Tests cover payload isolation, strict configuration, revoked/unverified identities,
competing workers, stale tokens, renewal, reopened SQLite persistence, transaction
rollback, guest requests, incomplete visit coverage, terminal retention, blocked
work and PV-owner review. Existing notification tests continue to cover expiry,
consent, incidents, leases and acknowledgement compatibility.

### Cross-project acceptance

A local test against the actual Chat implementation passed, including interrupted
partial cleanup and fresh-process redelivery over the real mTLS bridge. See
[the acceptance report](chat-erasure-acceptance.md) for reproduction, source hashes
and limits. Production subscriptions remain disabled until explicitly deployed.
