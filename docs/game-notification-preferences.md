# Native game notification preferences and Natara

PV stores the same game-notification choices edited by the native client and by
Natara. Chat can deliver these as private Discord messages. `/pv_account/register_push_token` remains unpublished.

## Native API

Both routes are protected POSTs through Transport, forwarded to PV's private
account backend with `response: "envelope"` and `replay_guard: false`:

- `/push/GetOption`
- `/push/SetOption`

Both receive `app_code`, `app_ver`, `market`, `pvid` and `otp` as form fields.
SetOption additionally receives `option`, a JSON string:

```json
[{"id":"hot_deal","is_active":1},{"id":"friend_request","is_active":0}]
```

Registration and each successful login save the selected world alongside the
new OTP in one transaction. PV verifies PVID/OTP and reads or writes that
world's preferences in one account transaction. The client cannot override
the world in the form. A pre-upgrade OTP without a binding receives code 3
and needs a fresh login. The native array always shows the selected world's
choices, even while a separate global mute suppresses delivery.
Invalid, frozen, expired, revoked or deleted credentials are rejected with
logical result 3. Invalid preference/form values return 2; service/storage
unavailability returns 14. These logical envelopes are protected by Transport.
Malformed or duplicate IDs/fields and non-integer flags are rejected atomically.

Success returns result code 1 with `ret_data` directly containing the full array
of ten `{id,is_active}` objects. A partial list changes only listed IDs. `null`
and `[]` are empty patches and do not reset other choices. There are no original
server default values available here; unset preferences use our defined all-zero
default. Native `is_active` is always integer 0 or 1, never JSON true/false.

| Stored ID | UI category |
| --- | --- |
| `do_not_disturb` | Do-not-disturb preference |
| `temple_detect` | Temple-detection notice |
| `hot_deal` | Hot-deal notice |
| `time_limit_event` | Time-limited event |
| `friend_request` | Friend request |
| `msg_receive` | Received message |
| `gvg_register` | Guild-war registration |
| `gvg_defense` | Guild-war defense |
| `gvg_offense` | Guild-war offense |
| `gvg_result` | Guild-war result |

These IDs and the array response shape follow the recovered CPVPush request and
option parser and the existing Fixture World option integration. They do not
establish the original notification scheduling/delivery semantics. World Do Not Disturb suppresses all nine gameplay categories, maintenance
reminders and maintenance entry denials. Suspension notices still require
account consent and global mute off. Disabling quiet mode leaves individual choices unchanged.

Guests may save preferences before linking Discord. Choices are keyed by PVID,
so linking does not discard them. Only linked accounts can receive DMs. All gameplay categories default off.

## Natara API

Use the existing private mTLS `manage` identity, authenticated
`X-Discord-User-ID`, and the linked player's own account. No editable target PVID
is accepted. Unlinked actors receive 404 `not_linked`.

```text
GET   /internal/natara/v1/players/me/game-notifications
PATCH /internal/natara/v1/players/me/game-notifications
```

PATCH requires the existing durable `Idempotency-Key` and JSON content type.
Choose one of these scopes per request.

- Set `{"global_do_not_disturb":true}` to silence all personal notifications,
  including account suspensions, and cancel earlier pending DMs. Use false
  to resume without changing any underlying choices. This does not silence
  public guild posts or replies to player commands.
- Set `{"server_id":4,"options":[{"id":"do_not_disturb","is_active":1}]}`
  to mute world 4. The player must have visited that world (409 otherwise).
  Writing the default value removes the override for that option.
- Omit server_id to change inherited game defaults. Older account-wide
  settings become these defaults. Global mute starts off. For example

```json
{"options":[{"id":"hot_deal","is_active":1}]}
```

It does not require registry `If-Match`. Get and successful Patch return:

```json
{
  "data": {
    "options": [
      {"id":"do_not_disturb","is_active":0},
      {"id":"temple_detect","is_active":0},
      {"id":"hot_deal","is_active":1},
      {"id":"time_limit_event","is_active":0},
      {"id":"friend_request","is_active":0},
      {"id":"msg_receive","is_active":0},
      {"id":"gvg_register","is_active":0},
      {"id":"gvg_defense","is_active":0},
      {"id":"gvg_offense","is_active":0},
      {"id":"gvg_result","is_active":0}
    ],
    "visited_server_ids": [4],
    "world_overrides": {"4":[{"id":"do_not_disturb","is_active":1}]},
    "global_do_not_disturb": false,
    "discord_linked": true,
    "delivery_implemented": true
  }
}
```

The implementation flag describes software capability. It cannot confirm that
a worker is running or that the player accepts DMs. Preserve exact body/key on uncertain retries; cached mutation
receipts may describe an earlier state. Perform a new GET to show the latest
choices. Writes are serialized and partial patches merge with stored values;
if two callers change the same ID, the last committed value wins. There is no
new cross-client conflict-resolution protocol. The native client can cache its
options and may not fetch Natara's changes until it next requests GetOption;
this implementation does not force a live UI refresh.

Keep `/players/me/notifications` separate: those existing preferences control
PV account notices, entry denials and maintenance reminders. Do Not Disturb takes precedence over both maintenance preferences.

## Storage, privacy and deployment

An additive SQLite table stores encrypted preference arrays, bound to the PVID
and existing account storage key. Account foreign-key deletion cascades to these
rows, and PV exports include `game_notification_preferences`. No device token or
notification-content history is stored by these endpoints. Do not log request
bodies, PVID/OTP or linked Discord identities for diagnostics.

The portable Transport platform config includes exact GetOption/SetOption routes.
Production still needs the updated PV/Transport configuration and explicit origin
gateway paths deployed. Do not publish the entire `/push/*` family or restore the
retired push-token registration route. The source tests cover native/Natara
sharing, guest linking, isolation, credential invalidation, encrypted persistence,
exports and erasure. No live client acceptance or production deployment occurred
in this change. Natara's UI is implemented separately in the Chat project.

## Submitting a world event

Use the same private PV listener, client certificate and world binding as
credential validation. POST JSON to `/internal/accounts/v1/notifications`.

```json
{"pvid":12345678,"kind":"friend_request","event_id":"friend_4019","ttl_seconds":300}
```

Supply a positive PVID and one of the nine category IDs above. Use a stable,
opaque event ID of 1–96 ASCII letters, digits, underscores or hyphens. Do not
include player text, names or credentials. The optional TTL is 1–86400 seconds.
Omission or zero uses NOTIFICATION_TTL (default five minutes). Retry transient
failures with the same event ID. PV remembers queued incidents per recipient,
category and world for 30 days. HTTP 202 covers accepted, suppressed and
duplicate submissions alike. A 400 indicates bad input, 403 an inactive
identity and 503 a temporary failure.

PV derives the world from the certificate and checks the current operator
agreement. It requires recorded access to that world, Discord linkage, category
consent and quiet mode off before writing the event in the SQLite transaction.
The game server supplies no recipient Discord ID or free-form DM text.

## Public maintenance broadcasts

Set BROADCAST_QUEUE_ORIGIN, BROADCAST_QUEUE_CA, BROADCAST_QUEUE_CERT and
BROADCAST_QUEUE_KEY separately from DM publication. Grant PV publish access
to the independent broadcast queue and enable PV workers. No player, PVID,
Discord ID or personal preference is needed for these public world events.

PV samples enabled worlds every 15 seconds. The first observation establishes
the baseline. A scheduled window inside NOTIFICATION_REMINDER_LEAD can
generate an immediate reminder. Entering client state 5 immediately queues
maintenance_started. PV waits for five minutes of continuous healthy
observations outside maintenance before queuing maintenance_completed.
Another outage during this wait resets the timer without repeating the
start notice. A gap longer than 45 seconds between samples restarts the
wait. This affects public announcements only. Players can connect as soon
as the world opens. Disabling a world drops its tracking state.
The latest pending transition per world survives restarts and uses
NOTIFICATION_TTL. Superseded or expired pending events are skipped. Jobs
already accepted by Queue cannot be recalled by cancelling a schedule.
Guild administrators choose channels and topics in Natara.

## Personal delivery

Chat consumes the independent notification queue. Configure PV workers with
NOTIFICATION_QUEUE_ORIGIN, NOTIFICATION_QUEUE_CA, NOTIFICATION_QUEUE_CERT
and NOTIFICATION_QUEUE_KEY. Enable NATARA_NOTIFICATIONS_ENABLED=1 with
the separate NATARA_QUEUE_ORIGIN, NATARA_QUEUE_CA, NATARA_QUEUE_CERT and
NATARA_QUEUE_KEY settings in Chat.

PV leases eligible events from its durable outbox and submits each with its
original creation time and notice ID as idempotency key. Published means the
broker accepted the event. Before sending, Chat calls POST
`/internal/natara/v1/notifications/authorize` with `{"id":"<notice_id>"}` using
the notifications certificate scope. A denial suppresses delivery. On approval
Chat compares the complete authorized payload, checks creation against erasures
and respects the earliest applicable deadline. Outages cause bounded retries.
A consent change cannot recall a DM already in flight.

If a personal notification fails with Discord HTTP 403 and error 50007,
Chat reports `{"id":"<notice_id>"}` to
`POST /internal/natara/v1/notifications/dm-unavailable` using the notifications
mTLS scope. This means DMs are unavailable. It cannot establish a deliberate
block. PV verifies the current recipient link and unexpired outbox entry,
applies global mute and returns `{"applied":true}`. A stale or repeated report
returns false. Chat retries the report without resending the message within
the job lifetime. Players can turn global mute off again in Natara.
