# Natara notification outbox

PV owns a durable encrypted outbox in its SQLite database. Natara pulls notices over the private mTLS API and performs Discord delivery. Default undelivered expiry is **five minutes**. The PV producer, preferences, scheduler and queue API are implemented; the separate Natara bot must implement actual Discord sending. Tests do not send real messages.

## Delivery and permission

Every current delivery explicitly has `delivery:"dm"` and `recipient_discord_id`. These are private player notices. Natara must never infer a public destination or fall back to a guild chat when a DM fails. Public broadcasts are not queued by this version; they require a separate explicit channel destination and permission policy. Account suspension must never become a public announcement.

Enable the existing player-service deployment with the base, Natara and player Compose files. Grant the worker's exact certificate URI SAN the `notifications` scope in `NATARA_IDENTITIES_FILE`. The example Natara identity has manage, catalog and notifications. A dedicated worker can have only notifications. Chain trust, manage, catalog or validate alone does not grant queue access. Use the existing private Natara listener and hybrid mTLS; never expose these routes through transport. The reference natara-client supports worker paths without an actor header.

| Environment | Default | Meaning |
| --- | --- | --- |
| `NOTIFICATION_TTL` | `5m` | Lifetime of new undelivered notices. |
| `NOTIFICATION_LEASE` | `30s` | Reservation, capped at event expiry. |
| `NOTIFICATION_REMINDER_LEAD` | `2h` | Lead time for subscribed reminders. |

Durations are positive whole seconds, at most 24 hours. Restart PV after changes; existing events retain their deadline. Scheduler checks every 15 seconds. Claim and ack enforce expiry synchronously. Event records are purged 24 hours after expiry; incident deduplication keys remain 30 days. Player deletion immediately erases their preferences, notices and deduplication keys. Logs have separate retention.

## Consent and producers

With its manage certificate, authenticated Discord actor and mutation Idempotency-Key, Natara uses GET/PUT `/internal/natara/v1/players/me/notifications`. PUT replaces preferences; omitted flags are false and omitted server IDs become an empty list:

```json
{"account_notices":true,"entry_notices":true,"maintenance_reminders":false,"server_ids":[]}
```

Consent defaults to false. At most 100 distinct positive server IDs are accepted. Unlinked users cannot set preferences. Turning a category off suppresses subsequent claims of its queued events.

| Kind | Trigger |
| --- | --- |
| `account_suspended` | Account freeze/policy change by PV Owner. Enqueued atomically with the account mutation. PVID, recipient and optional resume time; no private admin notes. |
| `maintenance_entry_denied` | World is actually in maintenance and submitted PVID/vs_token ownership verifies. World ID/name and optional start. Advise restarting the app to refresh discovery. |
| `maintenance_reminder` | A subscribed player's future manual-maintenance window reaches its lead time. |

Repeated denials are deduplicated per recipient/kind/incident beyond the delivery TTL. New manual starts and health outages are new incidents. Identical freeze writes do not notify again. Bad credentials cannot trigger victim DMs. Reminder subscriptions use explicit server IDs, or the player's most recently accessed world if empty. Generation is limited to a TTL-sized window after its due time, preventing very late reminders following an outage. Reminder expiry is capped at maintenance start. Rescheduled/disabled/ended maintenance, cleared suspension and opt-out cancel stale events at claim time. General announcements belong in channels or scheduled events; that broadcast workflow is separate.

Exports include personal preferences and retained notice data without worker identities or lease secrets/hashes. Queue deliveries contain no OTP, vs_token or transport secret.

## Worker API

POST with JSON and notifications mTLS scope. No actor, revision or Idempotency-Key is required. Worker identity comes from the certificate URI SAN. Bodies are limited to 16 KiB; duplicate and unknown keys are rejected.

`/internal/natara/v1/notifications/claim`: `{"limit":20}` (default 20, maximum 100). Returns `{"data":[]}` when idle or deliveries with:

- `delivery:"dm"`, `id`, `recipient_discord_id`, `pvid`, `kind`.
- Optional `server_id`, `server_name`, `maintenance_starts_at`, `resume_at`.
- RFC3339 `created_at`, `expires_at`, `lease_until` and opaque `lease_token`.

Event IDs and lease tokens are 43-character URL-safe values. Suspension/entry notices have priority over reminders, then older creation times first. Claims are transactional across consumers. Crashed workers' leases become available again with new tokens. Only token hashes are persisted in the encrypted queue document. Lost claim responses may cause another batch to be claimed; they do not replay the first response. Poll modestly, for example every five seconds while idle.

`/internal/natara/v1/notifications/ack`:

```json
{"id":"<event-id>","lease_token":"<lease-token>","outcome":"delivered"}
```

Outcomes are delivered (Discord accepted, not necessarily read), undeliverable (permanent refusal), and retry (transient error). Retry optionally supplies integer `retry_after_seconds` from 0 to 86400. PV uses at least that delay and bounded exponential backoff without extending expiry. Success is `{"acknowledged":true}`. The same terminal ack is idempotent for its worker/token. Wrong/replaced/expired leases return 409, notice expiry while leased returns 410, erased/purged IDs return 404. Other errors: 400 malformed request, 403 missing scope, 503 unavailable authority. An already-recorded terminal result may acknowledge idempotently after its old deadline.

## Natara sender contract

Check both expires_at and lease_until immediately before sending. Never send expired/unleased events. Claim batches small enough to finish in time. Apply shared global/per-route pacing from Discord bucket headers and Retry-After. Disable allowed mentions when displaying server names. Avoid logging lease tokens, private DM bodies and account data. A permanent DM refusal such as 50007 is undeliverable, never a public-chat fallback. Stop on invalid bot credentials and circuit-break broad DM-opening restrictions.

Exactly-once Discord delivery is not guaranteed: a send accepted just before a crash may repeat after lease recovery. Reconcile by event ID where possible; when a known successful send loses its ack response, retry the same terminal ack while valid rather than immediately resending. PV cannot stop a misbehaving consumer sending after expiry; respecting the lease is Natara's responsibility. A user-initiated status command remains the fallback.

Discord discourages DMing every member and can restrict rapid channel creation. Staying below a numerical rate limit does not permit unsolicited bulk messaging. See [Create DM](https://docs.discord.com/developers/resources/user#create-dm), [rate limits](https://docs.discord.com/developers/topics/rate-limits) and [error codes](https://docs.discord.com/developers/topics/opcodes-and-status-codes).

## Shared queue engine

Notifications now reuse the lease/retry engine described in
[service messages](service-message-queue.md). Their existing API, five-minute
expiry, consent, persisted fields and outstanding leases remain compatible.
Service erasure tasks have separate subscriptions and retention; notifications
permission alone cannot claim them.
