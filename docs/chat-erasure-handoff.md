# Chat erasure worker

Enable NATARA_ERASURE_ENABLED=1 with the Chat broker certificate and grant
consume on account-delete-chat. See the [cutover guide](service-message-queue.md).
Use the original event ID and UTC cutoff. Keep local deduplication receipts
across restarts. Never infer ownership from a display name or remove newer
messages. Respect evidence holds and route unresolved cases to review.
Only acknowledge a durably completed operation at Queue.

## Subsequent operator clarification on sensitive reports

Sensitive reports use support email or private developer Discord messages and
normal channel-specific retention. Relevant names may be retained privately to
handle harassment concerns. A new indefinite evidence archive/retention extension
was not approved. Evidence-hold tooling must not silently broaden that policy;
any exceptional retention must have a specific authorized reason, and reports
must not become public identifying feedback.
