# Prompt for the Blustone Chat implementation conversation

Implement the Chat side of Platform-V's private service-message queue. Work in the
Chat project; Platform-V's producer/API is implemented separately and has not been
deployed. Do not deploy, enable subscriptions, modify production or publish policy
changes as part of this implementation without a separate instruction.

Read these local contracts first:

- `D:/platformv/docs/service-message-queue.md`
- `D:/platformv/docs/service-messages-openapi.json`
- `D:/platformv/docs/natara-notifications.md`
- `D:/platformv/docs/policy-audit.md`

## Connection and permissions

Use the existing Natara-to-PV private HTTPS/mTLS connection and configured origin,
trust bundle, certificate and key. Do not place keys or tokens in logs, prompts,
commits or new documentation. The existing `natara-client` bridge now accepts
`/internal/services/v1/messages/` paths; rebuild/update the bridge from the updated
Platform-V source as needed. Keep its TLS requirements intact. Use the configured
origin rather than inventing a public URL. No public Transport route is involved.

PV must separately configure `SERVICE_MESSAGES_CONFIG_FILE`, mapping Natara's exact
certificate URI SAN to a stable Chat recipient. Existing `notifications` and
`manage` scopes do not grant erasure access. The same certificate may be explicitly
authorized for both. No subscription is deployed automatically. Implement opt-in
worker configuration and expose its availability in ordinary service diagnostics.
Do not treat an unconfigured/403 queue as successful deletion.

## Worker contract

Poll `POST /internal/services/v1/messages/claim` with `{"limit":1}` initially.
Response is `{"data":[]}` or a list of deliveries with:

- `id`: opaque 43-character delivery ID.
- `type`: exactly `discord_user.erasure_requested.v1` for this consumer.
- `payload`: exactly `{"discord_user_id":"<canonical Discord ID>"}`.
- `created_at`: UTC erasure cutoff.
- `lease_until` and opaque `lease_token`.

There is no PVID, global request ID, account credential or player notice content.
Validate the complete envelope and do not accept game messages or extra payload
fields. Never route this work into a Discord DM or public channel.

Keep the existing five-minute player-notification worker and consent rules working
unchanged. Reuse its HTTP/bridge infrastructure where useful, but erasure tasks
have different permissions, durable completion and retention requirements.

Persist task progress keyed by delivery ID, including the cutoff. Perform
idempotent erasure of Chat-owned personal data associated with that Discord ID
through `created_at`. Preserve newer activity if the user returns while this job
is delayed. Stop/reconcile in-flight processing and in-memory context so a reply,
feedback classifier or model callback cannot recreate erased old content after
cleanup. Coordinate concurrent jobs and multiple workers. A crash halfway through
erasure must resume safely; never rely only on an in-memory deduplication set.

Inventory and handle, as applicable:

- Roleplay transcripts: player prompts, model request logs, replies, metadata and
  retained scene context containing that person's data.
- Feedback originals, display-name attribution, summaries and current cached
  feedback; do not equate `state='closed'` with deletion.
- Assistant conversation caches, remembered facts containing player information,
  operation receipts and export-delivery tracking/copies under our control.
- Any other durable Chat-owned state found during implementation.

Do not delete unrelated users' records or whole mixed-user scenes indiscriminately.
A historical display name alone is not reliable ownership proof. Inspect legacy
attribution: where identity/time cannot be established safely, report a blocked
manual review rather than guess, silently skip data, or claim completion. Propose
minimal attribution for future feedback if needed so these requests can work.
Harassment/security case evidence may need authorized retention: preserve required
identities privately and report `blocked` with `retained_evidence` until an
operator resolves the scope. Do not silently retain it while reporting full erasure.
This work does not authorize making sensitive reports public or crediting public
feedback summaries by player name.

On completed durable erasure (or already-absent data), POST
`/internal/services/v1/messages/ack` with:

```json
{"id":"<delivery ID>","lease_token":"<current lease>","outcome":"completed"}
```

For transient failures, use `outcome:"retry"` with optional
`retry_after_seconds` (integer 0–86400). For unresolved work use `outcome:"blocked"`
and one of `reason:"manual_review_required"`, `"retained_evidence"`, or
`"unsupported_scope"`. Do not include arbitrary sensitive explanations.

Renew long-running work before lease expiry using
`POST /internal/services/v1/messages/renew` and only `id` plus `lease_token`;
use the returned `lease_until`. Default lease is two minutes, configurable in PV.
Do not perform newly scheduled destructive work under an expired lease. A 409
means the token is stale/expired; reconcile local completed work and permit safe
redelivery. A 403 means authority is absent/revoked; back off and surface a health
issue. Network failures/503 require bounded backoff. A 404 does not prove player
data was erased. Completed acknowledgements are idempotent for their service/token;
if the result is uncertain, retry the ack rather than repeating unnecessary work.

Deletion completion must not depend on a successful Discord DM. No automatic DM
is requested by this task. Discord's retained messages and external AI-provider
copies are outside local file deletion; document the boundary honestly.

## Verification and handoff

Test with a local stub or local PV stack, not real player deletions: claims,
empty queues, wrong message type, PVID rejection, lease renewal, worker crashes,
partial deletion, duplicates, mixed-user logs, legacy attribution gaps, newer
post-cutoff activity, callbacks racing deletion, retained evidence, unavailable PV
and revoked credentials. Re-run existing notification tests. Logs and metrics
must omit Discord IDs, content, lease tokens and high-cardinality task labels.

Report which stores can now be erased, unresolved attribution/evidence limitations,
configuration/deployment steps, and retention of minimal completion receipts.
Do not promise erasure of old encrypted backups or provider-held copies. The
separate off-VM deletion journal and tested restore reconciliation are still
pending in Platform-V/deployment; this queue alone does not solve resurrection.

## Subsequent operator clarification on sensitive reports

Sensitive reports use support email or private developer Discord messages and
normal channel-specific retention. Relevant names may be retained privately to
handle harassment concerns. A new indefinite evidence archive/retention extension
was not approved. Evidence-hold tooling must not silently broaden that policy;
any exceptional retention must have a specific authorized reason, and reports
must not become public identifying feedback.
