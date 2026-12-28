# Platform and world mail

PV serves both kinds of mail through the existing protected Transport
message group in player mode. Publish only the native routes through
Transport. Keep both publishing endpoints and the inventory receiver private.

Platform notices have one shared read and removal state across worlds.
World mail belongs to the world selected at login. PV validates PVID and OTP
and reads the OTP's world in the same transaction. A missing world requires
a fresh login. A client cannot select another inbox by supplying a server ID.

## Native requests

Send POST forms under /message/ with app_code, app_ver, market, pvid and otp.

| Operation | Additional fields and behavior |
| --- | --- |
| GetReceivedList, GetSentList | Newest first. start defaults to 0, length to 20 (1–100). after and before are exclusive ID bounds. Zero means unbounded. |
| GetUnreadCount | Counts visible unopened inbox messages. |
| Send | sender_pvid, receiver_pvid, content. Up to 400 UTF-16 units. Requires friendship, a recipient visit to this world and no block either way. Players cannot send items. |
| Read | target_list is one decimal ID. Opening a world reward collects it. Success returns target_list and unread_count. |
| Archive | target_list is one decimal ID. Collect rewards before archiving. |
| RemoveReceived, RemoveSent | target_list contains up to 100 comma-separated IDs. A trailing comma is allowed. Changes only the caller's view. |
| TakeAttachment | message_id. Success returns message_id, unread_count, content_result.item_list and zero currency fields. |

The two native clear operations can both send RemoveSent without a target
list. PV rejects that ambiguous request. Unclaimed rewards cannot be archived
or removed. Repeating a player Send may create two letters because the native
form lacks an independent message key.

## Private publishing

Send one JSON POST per recipient over the private mTLS management listener.

| Path | Caller |
| --- | --- |
| /internal/accounts/v1/mail | Active validator with a current owner agreement. PV derives the world from the certificate. The recipient must have a recorded visit. |
| /internal/platform/v1/mail | Dedicated identity granted platform_mail scope. Platform notices are text only. |

HTTP 202 acknowledges submission without revealing whether the account exists
or has visited. Retry the same event with identical content. Event IDs are
scoped to world, owner and player. Use up to 100 ASCII letters, digits,
periods, underscores, colons or hyphens. Content accepts up to 2,000 UTF-16
units. Optional expires_at is UTC Unix time in seconds. It can shorten the
mail retention period. Omit it for the normal deadline.

~~~json
{"pvid":123456,"event_id":"news-1","content":"Welcome to the new season."}
~~~

New mail is text only. Both publishing routes reject attachments. World
owners can distribute Fuel and Free Manda through the
[Supply Inbox](natara-api.md#world-supplies) instead.

## Owner mail through Natara

[World mail](natara-api.md#world-mail) uses the owner's actual player identity.
The privileged send does not require friendship. Blocks in either direction
suppress delivery. Ordinary player replies still require friendship and
a world visit. The game uses the sender's current nickname when reading mail.

PV stores one encrypted job in its own database. Its periodic worker checks
ownership, agreement and the same active Discord link before each batch.
A change of owner or loss of authorization stops remaining deliveries.
Each batch commits up to 64 ordinary world letters and its cursor together.
An eligible login creates a pending recipient in the same transaction as OTP
issuance. Closing a login window still allows already eligible recipients
to be processed. The worker discards the completed job body and keeps an
idempotency receipt. No external queue or Game Server update is required.

Each recipient has a separate letter. Sent mail and the sender's export can
therefore grow with audience size. Deleting either account removes the
shared letter, and deleting the sender cancels pending jobs.

## Redeeming existing attachments

Only letters issued before the switch can contain items. Leave the receiver
available until those grants settle or expire.

The recovered TakeAttachment success handler marks the cached item collected
immediately. A Queue acknowledgement cannot confirm inventory delivery.

Point MAIL_GRANTS_FILE at a JSON file and restart PV. Without the file,
text works and attachments are refused. Supply a separate outbound client
identity and mount the key read-only. Review pending grants before a transfer.
The configured owner, current accepted owner and issuing owner must match.

~~~json
{
  "worlds": [{
    "world_id": 4,
    "owner_discord_id": "123456789012345678",
    "url": "https://world.internal:9443/internal/mail/v1/grants",
    "ca_file": "/run/mail/world-ca.pem",
    "cert_file": "/run/mail/pv-client.pem",
    "key_file": "/run/mail/pv-client.key"
  }]
}
~~~

PV sends a JSON POST using mutual TLS 1.3 with SecP384r1MLKEM1024, a
four-second timeout and no redirects. It sends no OTP or message text.

~~~json
{
  "grant_id": "0123456789abcdef0123456789abcdef0123456789abcdef",
  "world_id": 4,
  "pvid": 123456,
  "item_list": [{"code":"local_ap_coupon","quantity":2}]
}
~~~

Return HTTP 200 after commit, including for an identical retry.

~~~json
{"grant_id":"0123456789abcdef0123456789abcdef0123456789abcdef","applied":true}
~~~

1. PV records a pending claim before contacting the world and releases its
   SQLite transaction. One random grant ID survives retries and restarts.
2. The world checks player eligibility, item rules and capacity. Commit the
   grant receipt and inventory changes together. Reject conflicting retries.
3. PV checks the matching receipt before marking mail collected. Later
   retries return the stored outcome without issuing another grant.
4. A lost reply leaves the claim pending. The next claim retries the same
   ID. Pending claims survive expiry because the world may have committed.
   A failed first Read keeps the reward unread. Open it again to retry.
   Read and TakeAttachment share the same grant ID. The stock UI may
   need an inventory refresh or new login to show the credited balance.

At worker startup PV attempts to recover up to 100 already-opened,
visible world rewards from earlier deployments within 15 seconds. It
skips frozen recipients and unopened mail. The same world authorization,
grant ID and receipt checks apply. Inspect stuck claims before replacing
rewards.

For SQLite worlds, [pkg/mailgrant](../pkg/mailgrant/receiver.go) supplies
Install and Receiver. Mount on a private listener requiring verified client
certificates. Configure the exact PV URI identity. Implement Credit using
only the supplied transaction. Reject deleted or unknown players and
coordinate with normal game saves so stale saves cannot overwrite rewards.
Back up receipts with inventory and erase them with the player.

## Data handling and rollout

SQLite stores encrypted bodies and attachment details. IDs, dates and states
remain queryable. Sent and received views share one deadline, seven days
(168 hours) from delivery by default. Reading, hiding and the legacy Archive
operation never extend that deadline. An earlier publisher expiry wins.
Expired mail disappears from lists, unread counts, direct reads and new
exports immediately. Exports include unexpired manually hidden letters.

The PV worker deletes expired rows in bounded batches every minute. It
protects an unresolved legacy item claim until the world acknowledges its
original grant key. The expired letter stays hidden during recovery.
Login events remember completed deliveries separately until the event
closes so a later login cannot recreate a deleted letter.

Set `MAIL_RETENTION_DAYS` to an integer from 1 through 365. This applies to
existing letters as well. Check the client notice before changing the
default. Already issued exports and backups have separate lifetimes.

Account deletion removes
both sides of shared correspondence. Claimed items follow world policy.

Before public rollout, review retention, verify friendship creation and
the configured world inventory callback, and check the native UI in two worlds. Verify
collection on open, inventory refresh, retries and cache behavior after switching.
