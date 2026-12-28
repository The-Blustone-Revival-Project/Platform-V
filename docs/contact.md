# Player support

The public form accepts plain text from players who cannot sign in or use Discord.
It cannot verify account ownership. Verify separately before disclosing records or
changing an account. Never ask for passwords, tokens or recovery codes.

## Configuration

- Enable both the account and notification queue publishers. Assign the
  **pv_support** duty using `PV_SUPPORT_DISCORD_IDS`, a comma-separated list of
  up to 32 distinct numeric Discord IDs. An empty setting disables intake.
- This assignment is independent of the registry role. A PV owner may also be
  assigned support. It grants no administrative actions or mailbox access.
  Restart PV to apply changes. Pending alerts are rechecked against this list.
  These are operational DMs, independent of personal game preferences.
- Set `SUPPORT_CONTACT` to the account origin plus `/contact` when ready.
  Route that path to the public PV listener along with `/web-api/*`.
  Host the five localized contact pages and shared assets at the account site.
  The optional `lang` parameter selects the redirect language. Use HTTPS.
- Keep the form unpublished until email delivery is staffed and tested. The
  email worker is a separate future component. A Discord alert alone cannot
  be used to read or answer a request.

## Submission

`POST /web-api/contact` requires the exact account Host and Origin, JSON
`{"email":"player@example.org","message":"Please help"}` and an
`Idempotency-Key` of 32 random lowercase hexadecimal characters. No cookie,
attachment, destination, actor, or URL parameter is needed. The client keeps
the key in memory for retries. HTTP 202 returns `status: queued` and a
16-character reference after the encrypted PV transaction commits both
outboxes. It does not confirm mailbox delivery. The reference grants no access.

The message limit is 4,000 characters and the body limit is 32 KiB. PV limits
accepted requests to three per reply address and 60 total in a rolling hour,
with 128 pending email submissions at most. Use additional request throttling
at the edge. Never log request bodies or include them in monitoring. A repeated
key with different content returns 409. Other outcomes include 400 for bad
input, 403 for origin mismatch, 429 for throttling and 503 for unavailable intake.

## Worker contract

PV submits `pv.support.email.v1` to `pv-support-email` with string fields
`reference`, `received_at` (UTC), `reply_to` and `message`. Only PV publishes.
The future email worker needs its own consume-only certificate. Use a fixed
operator mailbox and sender, validate Reply-To again, send the message as
plain text, deduplicate on reference and acknowledge only after acceptance.
Never send to a destination supplied by the player. Recheck expiry before
sending. Apply mailbox cleanup from the original receipt time.

PV transfers the body to the encrypted broker and clears its pending copy
after broker acceptance. Retry fingerprints expire after 24 hours from receipt
once handed off. The absolute delivery deadline is one calendar year from
receipt even after retries. The broker clears the body on acknowledgement or
expiry. Backup retention and mailbox copies are separate. Handle support
searches and erasures manually, including outstanding jobs and any restored copies.

Each assigned recipient gets a separate `pv_support_received` notification
with a 24-hour delivery window. Natara verifies the exact payload with PV.
Only the opaque reference goes into the alert. Do not grant Chat access to
the email queue.
