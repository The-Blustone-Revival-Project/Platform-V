# Player directory and operator notes

PV assigns new accounts the `player` kind. A provisioned NPC has the
`synthetic` kind. Freezing an account does not change its kind. When PV
first upgrades an existing database, only the provisioning source
`fixture-world-npc-v1` identifies the old roster. Names and PVID ranges
are never used to infer the kind.

Use the SQLite `player_directory` view for player population counts.
Friend searches and new referrals use this view. Village suggestions apply
the same account-kind check alongside world and relationship filters. Direct PVID lookups, existing relationships, mail references
and likes still work. Guilds and battle participants are selected by the
game server. Provisioning runs offline and does not emit signup events.

## Operator note

Each account has one optional `operator_note` (up to 1,000 characters).
It defaults to empty. Keep notes factual and brief, for example the
origin of a test account. Do not record credentials or sensitive reports.
Notes do not control authorization, visibility or account status.

Only trusted storage operators can edit notes in this revision. Use a
parameterized update through the PV storage transaction and verify that
one row changed. Bind the empty string to clear a note.

```sql
UPDATE accounts SET operator_note = ? WHERE pvid = ?;
```

PV does not expose notes through public profiles, game responses, Natara
or automatic player exports. Treat notes about people as private account
data when reviewing access requests. Account deletion removes the note
with the account row. Database backups can retain earlier versions.

## Village visitors

The native client draws villagers from a shared cache. PV supplies candidates
through `/relation/GetSuggestedFriendList` during lobby entry. It cannot
guarantee a particular number of visible visitors or evict a cached character.

PV takes the world from the authenticated game session. It excludes the
viewer, synthetic, frozen and deleted accounts, existing friendships, pending
requests and blocks in either direction. Friends can still appear via normal
friend lookups. PV asks the world to confirm a current save and leader before
suggesting a player, then rechecks the session and relationships. A missing
or unavailable [world summary](game-server-validation.md#village-profile-lookup)
results in an empty suggestion list. No fallback crosses world boundaries.

Set `VILLAGE_VISITOR_WEIGHTS` to a JSON array of six positive, nonincreasing
integers up to 10000. The default is `[100,50,20,10,3,1]`.

| Last activity, inclusive upper bound | Weight |
|---|---:|
| 15 minutes | 100 |
| 1 hour | 50 |
| 6 hours | 20 |
| 1 day | 10 |
| 3 days | 3 |
| 7 days | 1 |

Sample without replacement. Older visits are fallback only. The random
ordering seed changes every ten minutes for each viewer and world. The
client normally requests ten players from offset zero. A single callback
checks up to 100 candidates from the requested offset, so a large number
of reset accounts can leave some slots empty.

Game Chat presence is stubbed. Until it supplies timestamps, social profile
`utc` and selection weights use the last PV visit for the selected world.
An unknown visit produces zero. Reading a profile does not refresh activity.
A long uninterrupted game session may look idle. No heartbeat or additional
presence writes are required. The client controls the ten-minute status label.
