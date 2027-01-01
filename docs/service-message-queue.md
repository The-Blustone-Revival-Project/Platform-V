# Account work and broker cutover

PV records intent in the same SQLite transaction as the account change.
Only the independent Queue service leases work to consumers. The private
PV service listener accepts export contributions. It cannot dispatch jobs.
See [account workers](player-services.md#independent-account-workers) for
the broker roles, mounted credentials and collection deadline.

## World service registry

PV plans export participants at request time and erasure participants when
deletion commits after any grace period. Extend SERVICE_MESSAGES_CONFIG_FILE
using [the example](../config/service-messages.example.json). Merge entries
into the existing file so Chat and existing worlds keep their identities.

Each world-service entry has one server_ids value, a role, an app_code,
a stable recipient and at least one private SPIFFE identity. Enable exports
and erasures independently. Register event and fulfillment for both. PV
requires a matching game entry, rejects duplicate roles within a world,
and contacts only services for distinct visited worlds. Unknown visit
history remains visible as incomplete. A service can have no records for
a visitor and should contribute empty lists. Registration applies to future
plans only. Drain existing work before retiring any identity or role.

Each role R on world N consumes export-R-world-N and account-delete-R-world-N.
PV publishes R.export.v1 with part_id and pvid, or R.erase.v1 with pvid.
Every deletion has its own durable job receipt. Completion clears the
routing subject. Exports require an authenticated upload from the assigned
recipient. A successful queue acknowledgement alone cannot satisfy a part.
The signed archive stores these contributions under Worlds/N/Service-R/.
The immediate platform-only download remains limited to platform data.

PV keeps PVIDs reserved after erasure and removes live account and visit
records. Delayed gameplay projections require an existing visit. The world
and award services persist their own minimal deletion markers. Retain these
markers when restoring a database and reconcile deletions since the backup
before resuming consumers. Gameplay resets must never create markers.

## Upgrade sequence

1. Back up both databases. Review pending, blocked and leased erasures in the
   owner list. Reconcile ambiguous Discord sends before moving producers.
2. Provision the workflow contracts, scheduler and identity grants on Queue.
   Configure PV and Chat with separate broker client certificates. Verify the
   original PV notification scope and recipient mappings for private callbacks.
3. Pause writers briefly and stop the old consumers and publishers. Do not mix
   old and new binaries on the same databases. Start the new broker consumers
   and PV workers, then resume requests.
4. Pending PV requests and recipient outboxes publish under their original
   random IDs. Previously leased work waits for the later of retry time and
   lease expiry. Notifications retain their original expiry. Completed,
   cancelled and blocked deliveries stay closed to automatic publication.
5. Check broker receipts, blocked counts and dead letters. Verify a synthetic
   account export, consent check and deletion before retiring the old images.
   Rollback requires stopping writers and reconciling accepted jobs against
   the checkpoint. Never blindly replay Discord sends or restore erased data.

A network outage leaves work in the encrypted outbox. Broker retries use
identical keys. A crash after Discord accepted a DM can still cause duplicates.
No retroactive recipient discovery is possible if historical erasures lack
a recorded recipient.

## Configuration

| Setting | Default | Constraints |
| --- | --- | --- |
| `SERVICE_MESSAGES_CONFIG_FILE` | unset | Exact URI SAN to stable recipient mappings, independent of other scopes. |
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
- `discord_user.erasure_requested.v1` carries discord_user_id, event_id and the original created_at cutoff.

Neither message contains the other audience's identifier, a global request ID,
credentials, profile, nickname, reason, other destinations or internal worker
metadata. Game recipients are selected from recorded visits, including visits to
now-disabled server listings. Missing, erased or unsupported worlds are blocked for review. Incomplete history creates a blocked
`coverage_incomplete` marker; PV never broadcasts a PVID to unvisited partners.
An unconfigured visited game or linked Chat destination creates a
`recipient_unconfigured` blocked task. Guests without a Discord link produce no
invented Chat identity. Unknown guest Chat history needs separate verification.

A Chat task applies to personal data under that Discord identity through the
message's `created_at` cutoff. Consumers must avoid erasing newer unrelated
activity if the user returns or creates a new account while delivery is delayed.
Enable Chat dispatch only with corresponding player-facing scope communication.
PV does not delete Discord's own messages or independent providers' copies.

## Broker delivery

Chat consumes account-delete-chat with only discord_user_id, event_id,
created_at and the event type. The cutoff is immutable. Each world consumes
account-delete-world-ID with only pvid and the event type. Acknowledge after
durable local erasure. Retry holds or storage failures, and reconcile dead
letters before redrive. The parent confirms PV cleanup separately.
PV marks a recipient completed only on a successful broker receipt.
Once submission starts, PV cannot safely cancel or reroute that event.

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
