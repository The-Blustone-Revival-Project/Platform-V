# Player notification delivery

PV stores an encrypted outbox and publishes private messages to the notification
queue. Chat consumes with its own broker identity. Guild announcements use a
separate broadcast queue. Never redirect failed DMs into a public channel.

## Delivery and permission

Enable the existing player-service deployment with the base, Natara and player Compose files. Grant the worker's exact certificate URI SAN the `notifications` scope in `NATARA_IDENTITIES_FILE`. The example Natara identity has manage, catalog and notifications. A dedicated worker can have only notifications. Chain trust, manage, catalog or validate alone does not grant queue access. Use the existing private Natara listener and hybrid mTLS; never expose these routes through transport. The reference natara-client supports worker paths without an actor header.

| Environment | Default | Meaning |
| --- | --- | --- |
| `NOTIFICATION_TTL` | `5m` | Lifetime of new undelivered notices. |
| `NOTIFICATION_REMINDER_LEAD` | `2h` | Lead time for subscribed reminders. |

Durations are positive whole seconds, at most 24 hours. Restart PV after changes; existing events retain their deadline. Scheduler checks every 15 seconds. Claim and ack enforce expiry synchronously. Event records are purged 24 hours after expiry; incident deduplication keys remain 30 days. Player deletion immediately erases their preferences, notices and deduplication keys. Logs have separate retention.

## Consent and producers

With its manage certificate, authenticated Discord actor and mutation Idempotency-Key, Natara uses GET/PUT `/internal/natara/v1/players/me/notifications`. PUT replaces preferences; omitted flags are false and omitted server IDs become an empty list:

```json
{"account_notices":true,"entry_notices":true,"maintenance_reminders":false,"server_ids":[]}
```

Consent defaults to false. At most 100 distinct positive server IDs are accepted. Unlinked users cannot set preferences. Turning a category off suppresses pending sends.

| Kind | Trigger |
| --- | --- |
| `account_suspended` | Account freeze/policy change by PV Owner. Enqueued atomically with the account mutation. PVID, recipient and optional resume time; no private admin notes. |
| `maintenance_entry_denied` | World is actually in maintenance and submitted PVID/vs_token ownership verifies. World ID/name and optional start. Advise restarting the app to refresh discovery. |
| `maintenance_reminder` | A subscribed player's future manual-maintenance window reaches its lead time. |

Repeated denials are deduplicated per recipient/kind/incident beyond the delivery TTL. New manual starts and health outages are new incidents. Identical freeze writes do not notify again. Bad credentials cannot trigger victim DMs. Reminder subscriptions use explicit server IDs, or the player's most recently accessed world if empty. Generation is limited to a TTL-sized window after its due time, preventing very late reminders following an outage. Reminder expiry is capped at maintenance start. Rescheduled/disabled/ended maintenance, cleared suspension and opt-out cancel stale events at claim time. General announcements belong in channels or scheduled events; that broadcast workflow is separate.

Exports include personal preferences and retained notice data without worker identities or lease secrets/hashes. Queue deliveries contain no OTP, vs_token or transport secret.

## Delivery authorization

Before a DM, Chat calls POST /internal/natara/v1/notifications/authorize with
`{"id":"<notice_id>"}` over the private PV connection. Send only when allowed,
the returned template and recipient match the job, and the deadline and lease
are still live. Acknowledge at Queue after recording a delivery receipt.
An unavailable authority requires retry. A denied delivery must not be sent.
See the [cutover guide](service-message-queue.md).

## Personal mute controls

[Game notification preferences](game-notification-preferences.md) cover world-specific
settings, global mute and the notifications-scoped dm-unavailable callback.
A 403 with Discord code 50007 triggers global mute. Ordinary permission errors,
timeouts and rate limits do not. The player can resume DMs in Natara.
