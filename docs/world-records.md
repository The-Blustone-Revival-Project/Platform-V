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
to mypage-world-ID. Only the matching world may publish to gameplay-world-ID.
Set WORLD_GAMEPLAY_ENABLED=1 on the world. Set PLAYER_RESET_HONOR_WORLD
to Test's ID on PV to feature the reset count above both views. Other worlds
may offer resets without displaying the badge.

A world saves counters and an increasing revision in the same local SQLite
transaction as gameplay. Each change creates a durable gameplay event. Queue routes
player progress and settled attacks to My Page. The attached private projection
is a complete after-state for that revision, so reordering, duplicates and a
late cutover baseline cannot double-count. The battle-only subscriber never
receives this projection. There is no periodic refresh or legacy publisher.
PV processes bounded batches and accepts only newer revisions. Keep the
source database and its revisions across upgrades. A rollback to older
revisions requires reconciliation with PV.

Fight Club WebView requests carry the authenticated player and configured
world to the private event service. PV sends no victory total. Only the
independent fulfillment ledger determines event eligibility. Configure
FIGHT_EVENT_WORLD, FIGHT_EVENT_URL (private HTTPS /internal/event) and
FIGHT_EVENT_KEY together with WEB_TRANSPORT_ENABLED. Serve reviewed static
assets from the account origin and route /web/fight-club and /web-api/fight-club
including /claim through the device-bound adapter. Disable caching and URL
logging on authenticated routes.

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
- Highest stage records sequential clears before the stage 500 rewind. Older
  snapshots use the previous distinct-stage count. Mirage depth is the
  deepest floor reached. Dispatches count completed runs, including runs
  finished before cancellation. New event counters start at rollout.
- Discovery names come from the world's hunter catalog with the next
  gameplay snapshot. Only discovered references have dates or names.
  My Page shows the count. First discovery dates stay in storage and exports.
- Account likes come from the global social total. Chat, fuel support and
  jewel counts do not participate in rankings. Old cached entries are filtered.
- Jewel totals combine all sources. New acquisitions contribute once to rarity
  (1–5) and once to a stat family (1–12) and equipment slot (1–3). Old source
  totals remain as unclassified acquisitions. Sold jewels still count.
- Fight Club excludes practice results. The first ranked attack to achieve
  a better numerical place (lower is better) saves its UTC completion date,
  attack lineup and combined server power at battle start. Equal placements
  keep the original record. The local league has three positions. Rank
  leaders share placement only, never another player's team or power.
- A Blitz attack wins by
  clearing the camp. Incoming Blitz combat is not simulated. Leave defense
  counters absent until actual outcomes exist. Placing defenders earns points
  but does not count as a victory.
- Fuel requests and assists count accepted guild actions once, regardless
  of fuel amount. Chat message counts and streaks are lifetime only.
- Received and used are net changes per successful gameplay operation.
  Passive regeneration before a request, opening balances and external
  adjustments are excluded. Manda is the world balance. These counters
  are for fun and cannot reconcile a currency ledger.
- Count each hunter or jewel, including bonus slots. The personal 4-star
  or better ratio uses regular Manda and GC2/GC10 ticket draws, excluding
  the guaranteed eleventh slot, selections, tutorial, daily and event draws.
  My Page combines all recruitment sources into one ranked total. Show
  rarity at draw time separately. Older source counts without rarity stay
  unclassified. Only the total and the qualifying ratio have rankings.
  Private `hunter_pulls` counts each granted recruitment slot by hunter
  reference, including duplicates, tutorial, selection and guaranteed draws.
  It excludes non-recruitment grants and has no historical backfill. Lifetime
  totals survive resets. Only the owner export includes this breakdown.
  This describes observed outcomes and does not predict the next draw.

## Lifetime rankings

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
  Top 5% and bronze through Top 10%. Other ranking controls use a neutral medal. Tap the row for details.
- Rank received and spent amounts separately. Wealth is received minus
  spent, including negative and zero net results for players with activity
  in that currency. Require ten such players per currency. For the recruitment rate,
  compare only players with 100 or more qualifying draws, using exact
  fractions. The same 10-player minimum applies to this smaller group.
- Only the honor world ranks resets. Switching to current run hides all
  rankings. Account erasure deletes cached rankings alongside the records.
- Only authenticated My Page responses include the top five places and
  current confirmed nicknames per metric. Equal scores share a place.
  Break ties at the five-name cutoff by player ID. Omit frozen, erased,
  unnamed and players blocked in either direction without renumbering.
  Require a recorded visit to the same world before returning names or amounts.
  First place (including ties) shows the daily net amount for fuel, rupees,
  helium, invitations and free Manda. Net is recorded inflow minus spending.
  Paid Manda is excluded. Exports omit other players' leaderboard entries.
- Fight Club shows the last observed invitation balance for every listed
  holder. Spending this league and most spent in a league still show amounts
  only for first place, including ties. Held can include grants
  and regeneration, and may lag gameplay. Count a spend only on a charged
  start. The week follows Game Server `clubSeason` (Monday 00:00 UTC).
  Suppress stale weekly rankings until the new daily calculation. Lifetime
  usage survives resets. Held clears until the next observation. No backfill.
  A high total alone does not establish misconduct.
- Deploy PV before enabling the updated world publisher. Older consumers
  reject unknown snapshot fields. Existing rankings refresh the next UTC day.

Use one ranking worker per PV database. Daily refreshes use short read and
write batches. A derived ranking may reflect changes during the scan. Retain
the last published results if a refresh fails and monitor world_rankings_pending.

## Fight Club faces

Before packaging the static site, run
`python tools/stage_hunter_faces.py PATH_TO_PORTRAITS` with your own
portrait directory. Use `--site PATH` for a separate release tree.
The 98 base PNGs live under `site-assets/hunters/` and are excluded from
version control. Awakened forms use the base face. No trainer can join an
attack team. Browsers load the faces from the same origin as My Page.
