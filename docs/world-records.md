# World records and save resets

Test remains world 1. A new world gets its own identity, storage and queue grants.

## Player controls

Use the existing Natara management mTLS identity and X-Discord-User-ID header.
The following routes are relative to /internal/natara/v1/players.

- GET /me/reset-worlds returns data.pvid and data.worlds, each with server_id
  and name. Only linked players with a recorded visit to an available,
  opted-in world can request a reset. The catalog and registry expose
  supports_reset. It defaults to false. Server owners can PATCH the capability.
- POST /me/world-reset requires a fresh Idempotency-Key per confirmation and
  JSON such as `{"server_id":4,"confirm_pvid":42}`. PV derives the player
  from the Discord link. The supplied PVID only detects account changes.
  Reuse the same key after an uncertain submission. Success returns
  data.server_id, data.job_id and state submitted. A 409 means eligibility
  changed. A 503 leaves submission uncertain. Never promise completion.
- Natara offers /reset-world only in DMs. The player must close the game
  on every device and explicitly confirm within 90 seconds. Each queued job
  expires in five minutes. Keep account deletion entirely separate.

Grant the PV account queue identity publish access to fixture-reset-world-ID.
Only that world may consume. Enable WORLD_RESET_ENABLED=1 before advertising
the capability. Disable it in the registry before draining outstanding jobs.

## Background records

Set PLAYER_STATISTICS_WORLDS to comma-separated decimal world IDs on PV
and enable account queue credentials. Grant that PV identity consume access
to player-statistics-world-ID and only the matching world publish access.
Set WORLD_STATISTICS_ENABLED=1 on the world. Set PLAYER_RESET_HONOR_WORLD
to Test's ID on PV to feature the reset count above both views. Other worlds
may offer resets without displaying the badge.

A world saves counters and an increasing revision in the same local SQLite
transaction as gameplay. The background publisher samples dirty rows every
15 seconds and refreshes daily. PV processes bounded batches every five
seconds and keeps only the newest snapshot for each visited world. It never
adds snapshots together. Keep the source database and its revisions across
upgrades. A rollback to older revisions requires reconciliation with PV.

My Info and account exports include the private records. Full deletion
removes PV records and visits, so late deliveries cannot recreate them.
Enable account erasure on participating worlds so their local copies are
also removed. Backups follow their own retention period.

## Reading the counters

- Lifetime and current run start with observed activity. Existing saves
  supply known hunter references and cleared stages. A blank discovery
  date indicates an earlier discovery with no reliable timestamp.
- A sign-in is a successful lobby entry on a distinct UTC day. Retain the
  last date, running streak, best streak and count, without a daily log.
- Adventure stages and areas count distinct progress in the furthest run.
  Stage victories include successful repeated manual completions.
- Received and used are net changes per successful gameplay operation.
  Passive regeneration before a request, opening balances and external
  adjustments are excluded. Manda is the world balance. These counters
  are for fun and cannot reconcile a currency ledger.
- Count each hunter or jewel, including bonus slots. The personal 4-star
  or better ratio uses regular Manda and GC2/GC10 ticket draws, excluding
  the guaranteed eleventh slot, selections, tutorial, daily and event draws.
  This describes observed outcomes and does not predict the next draw.

## Private lifetime rankings

The existing PV worker checks each configured world every minute. It computes
rankings once per UTC day after records arrive. A restart resumes a missed
refresh. Each world publishes a complete set together. My Info looks up the
signed-in player's cached percentages and date. It never sorts other players
on a page request. Numbers may change before the badges refresh.

- Compare players who have records in that world, including guests and
  excluding synthetic accounts. A badge needs at least 10 eligible players.
- Count everyone who scored at least as high, divide by the eligible
  population and round the percentage up. Two players tied for first among
  100 both get Top 2%. No one gets Top 1% before 100 players qualify.
- Hide zero results and Top 100%. Award gold for Top 1%, silver through
  Top 5% and bronze through Top 10%. Other ranks use a plain badge.
- Rank received and spent amounts separately. For the recruitment rate,
  compare only players with 100 or more qualifying draws, using exact
  fractions. The same 10-player minimum applies to this smaller group.
- Only the honor world ranks resets. Switching to current run hides all
  rankings. Account erasure deletes cached rankings alongside the records.
  No other player's score or identity is included in the results.

Use one ranking worker per PV database. Daily refreshes use short read and
write batches. A derived ranking may reflect changes during the scan. Retain
the last published results if a refresh fails and monitor world_rankings_pending.
