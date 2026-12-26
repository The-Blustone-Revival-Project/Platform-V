# Profile country and Activity Supply time

These settings belong to a PV account, including a guest account. See
the [private Natara API](natara-openapi.json) for the request schemas.
A player can link a guest account later to change settings in a Discord DM.

## What a player sees

In a DM, open **/account → Profile country**. Asking Natara to change a
flag opens the same private view. Only the linked player can use its controls.

> **Profile country**\
> 🇯🇵 Japan · 1 change left\
> Other players can see this flag on your profile. Your supply times stay the same.\
> **Choose country** · **Close**

Search by localized country or territory name or by two-letter code. Show
the name and code with each flag so the picker also works without emoji.
Offer only codes supported by PV. Selecting an option previews it.

> **Change your profile country?**\
> 🇯🇵 Japan (JP) → 🇨🇦 Canada (CA)\
> This changes your flag in every world. You can only do this once.\
> You won't be able to switch back.\
> **Use my one change** · **Cancel**

After a successful save, show **Canada (CA) · No changes left** and explain
that the game may need another sign-in to refresh a cached flag. Reopening
the menu shows the current country without an edit button.

| Situation | Natara's behavior |
| --- | --- |
| No linked account | Offer the existing account link flow. |
| Country unset | Show **Choose your first country**. Preview with **Set country** and explain that one later change remains. |
| Same country selected | Say “That's already your flag.” Don't send a write. |
| Cancelled or expired | Discard the preview. Leave the account unchanged. |
| Another user clicks | Reject the interaction. Never reveal the owner's setting. |
| A player types a country in conversation | Open the private picker. Only a deliberate button click can save it. |

Bind each preview to the Discord actor, linked PVID, current code, chosen
code and originating interaction. Expire unused previews after two minutes.
Stop accepting input on submission. Multiple open menus can still race, so
PV enforces the lifetime limit.

## How PV initializes the flag

Keep a single country and change-used bit per PVID. Both survive linking,
changing devices, signing in again and switching worlds. Existing accounts
without a real saved country start unset. The old login response's constant
`US` is a placeholder and gives no evidence of the player's country.

On successful guest registration or authenticated account login, including
`vs_token` login, take the first supported explicit region from
`extra_data.locale` while the country is still unset. The Android client
uses the first configured locale's `Locale.toString()` value. Parse the
region field, including Android's script suffix convention. Accept equivalent
language tags as well. Never derive a region from language alone.

| Input | Initial flag |
| --- | --- |
| `en_US`, `en-US` | United States (US) |
| `zh_TW_#Hant`, `zh-Hant-TW` | Taiwan (TW) |
| `ja`, `en`, `es-419`, missing, invalid or unsupported region | Unset |

An unset account may receive a later valid locale or the player's first
manual selection, whichever commits first. Neither consumes the one change.
A device locale can never overwrite an existing selection. Ignore unauthenticated
discovery calls for this purpose. Retain only the chosen code and change-used
bit for this feature. Include both in account export and erase both on deletion.

Supply the same `country_code` in account and social profile responses.
Map unset to the native empty string for the default flag. The client draws a
separate flag on the profile page. Leave the portrait file, guild region,
language, world choice and schedule unchanged. The flag expresses a player
preference and makes no claim about residence or physical location.

## Private API

Use the existing [player command authorization and retry rules](natara-implementation-handoff.md#authorization-and-durable-operations).
Natara needs mTLS with `manage` and the authenticated interaction's
`X-Discord-User-ID`. PV resolves the linked account. The confirmation PVID
guards against a changed link and cannot select another account.

| Method | Path | Result |
| --- | --- | --- |
| GET | `/internal/natara/v1/players/me/country` | Read the current setting and supported codes. |
| PUT | `/internal/natara/v1/players/me/country` | Set the first country or consume the single change after confirmation. |

GET returns `data.pvid`, `data.country_code` (null when unset),
`data.changes_remaining` (0 or 1) and `data.supported_country_codes`.
Use the intersection of standard two-letter country and territory codes
with the stock client's flag artwork. Exclude the fallback sprite and the
nonstandard `VS` entry. Natara localizes labels and submits uppercase codes.

For example, after reading PVID 123456 and Japan, send JSON with a new
`Idempotency-Key` for this confirmed operation.

```json
{
  "confirm_pvid": 123456,
  "expected_country_code": "JP",
  "country_code": "CA"
}
```

All fields are required. Send explicit `null` as the expected country only
when the read returned null. The target must be a supported code. There is
no clear or reset operation. A successful change returns HTTP 200.

```json
{"data":{"pvid":123456,"country_code":"CA","changes_remaining":0}}
```

In the same transaction as the player command receipt, check the live
link and expected country, then conditionally write the new value.

| Current state | Confirmed target | Result |
| --- | --- | --- |
| Unset | Supported code | Set first country, 1 change remains |
| Set | Same code | No change, preserve remaining count |
| Set, 1 change left | Different supported code | Replace country, 0 changes remain |
| Set, 0 changes left | Different supported code | Reject, preserve country |

Use a conditional insert or update so concurrent initializations and edits
cannot both succeed against the same prior state. Reject a stale preview
even when a locale filled an empty country during confirmation. Otherwise
a free first selection could silently become a permanent change.

| Response | Recovery |
| --- | --- |
| 404 `not_linked` | Offer linking. |
| 409 `country_changed` | Link or country changed. Read again and require a fresh preview. |
| 409 `country_change_used` | Show the current flag as read-only. |
| 409 `idempotency_conflict` | Stop and reconcile the command. |
| 422 `invalid_country` | Refresh supported choices. No change consumed. |
| Timeout or 503 | Retry with the same actor, key, path and exact JSON bytes. If uncertain, read the account again. |

Use the existing seven-day player receipts. An exact replay returns the
original result, which can predate a subsequent edit. Read current state
before offering any further action. The lifetime limit survives receipt expiry.

## Local supply times

PV stores signed minutes east of UTC. For example, UTC+05:45 is 345 and
UTC-03:30 is -210. The public country flag has no effect on this setting.

### Automatic and manual modes

- **Automatic** is the default, including for guests. On successful native
  sign-in, PV uses the local GeoLite result to compute the current offset
  and the instant and offset of the next clock change, if one is known.
  It discards the location name. A lookup miss leaves the existing schedule
  intact. Without any estimate, Fixture World uses UTC.
- **Manual** keeps a fixed offset across sign-ins and devices. Players can
  enter an offset or search for a city in Natara. The picker converts the
  city's current offset to minutes before confirmation. The player must
  adjust a fixed offset themselves for seasonal clock changes.

A new player can use their first estimate immediately. For a player who
has already visited a world, a different schedule starts at the next
midnight on the current schedule. Existing players upgrading from UTC
complete that UTC day. Keep the four claim receipts through a change,
including when a date repeats across the international date line.

An automatic seasonal transition happens at its actual instant, even
during an open session. PV accounts for the change when it calculates
today's delivery windows and the end of the supply day. Each successful
lookup refreshes the next transition. If no lookup succeeds before a
second seasonal change, the last known offset remains until sign-in
provides another estimate.

### Private scheduling API

Use the same actor, certificate and receipt rules as the country picker.
GET `/internal/natara/v1/players/me/time-zone` returns a schedule. Times
ending in `_utc` are Unix seconds. The country is for optional suggestions.

```json
{"data":{"pvid":123456,"country_code":"JP","mode":"automatic","offset_minutes":540,"revision":1,"now_utc":1800000000,"pending_offset_minutes":null,"effective_at_utc":null,"next_transition_utc":null,"next_offset_minutes":null}}
```

PUT to the same route with the PVID and revision from the preview.

```json
{"confirm_pvid":123456,"revision":1,"mode":"manual","offset_minutes":345}
```

Manual accepts an integer from -720 to 840 inclusive. Zero explicitly
selects UTC. For Automatic, send
`{"confirm_pvid":123456,"revision":2,"mode":"automatic"}`.
Omit `offset_minutes` entirely. This cancels any pending manual choice
and resumes estimation at the next successful sign-in.

PUT returns the same shape as GET. The mode governs lookups immediately.
A null `offset_minutes` uses the world default. A pending schedule starts
at `effective_at_utc` with `pending_offset_minutes`. Separately,
`next_transition_utc` and `next_offset_minutes` describe the next known
automatic clock change. If the current supply day ends before that change,
PV reports the pending schedule's next transition instead.

On HTTP 409 `time_zone_changed`, refresh the menu and confirm again.
HTTP 422 `invalid_time_zone` means the choice was rejected. New command
receipts and exports contain numeric settings. Account erasure removes
the settings. At startup PV converts profiles from the earlier local build
and removes the old name columns. Existing signed exports and past backups
remain unchanged.

### IP lookup for Automatic mode

Transport selects the connection address using an explicit deployment
setting. PV owns the optional local GeoLite City database and the player's
supply time preference. This keeps the database and its updates out of each
Transport replica.

| Transport source | Address selection |
| --- | --- |
| Direct socket | Read the peer IP without the port. Ignore forwarded headers. |
| Trusted proxy | Require an approved immediate peer and one valid IP in the configured header. For the Front Door deployment the peer is Caddy and the header is `X-Azure-SocketIP`. |

Never choose proxy mode just because a header is present. If proxy
verification fails or the address is missing, ambiguous or unusable, omit
the hint. Falling back to the proxy's own socket would locate the gateway.

Build a fresh internal `X-Blustone-Client-IP` header only for the mTLS
platform login backend on `/v2/account/RegisterGuest` and
`/v2/account/Login`. Never copy a caller's version of that header or
forward the address to game worlds. Keep it out of logs and receipts.

After successful authentication or registration, PV skips lookup in
Manual mode. In Automatic mode use the address in memory and retain only
the offset and the next transition for scheduling. A lookup failure must
not block login or displace an existing schedule.

### Configuring the local database

1. Obtain a GeoLite2 City or GeoIP2 City binary database from MaxMind
   under your own account. For Compose, place it at
   `config/geoip/GeoLite2-City.mmdb`. Set
   `GEOLITE_CITY_FILE=/config/geoip/GeoLite2-City.mmdb` in the environment.
   The default is empty and disables lookups. The account process needs
   read access only. Keep download credentials outside the container.
2. Configure Transport's `client_ip` for the actual ingress. A geolocation
   estimate can point to a mobile carrier or VPN exit. Use it for
   scheduling only. Review the player notice before enabling the feature.
3. Follow [MaxMind's update instructions](https://dev.maxmind.com/geoip/updating-databases/).
   Mount the directory and replace the file atomically. Never truncate a
   mapped database. PV opens it at startup and reloads hourly. A failed
   replacement keeps the previous reader and logs `geoip_city_unavailable`.
   For the optional reader test set `TEST_GEOLITE_CITY_FIXTURE` to an absolute
   path to [MaxMind's sample database](https://github.com/maxmind/MaxMind-DB/blob/main/test-data/GeoLite2-City-Test.mmdb)
   and run `go test ./internal/region -count=1`.

### How the stock client displays Activity Supply

The game server supplies two separate inputs. The gauge uses the clock
initialized from `/reference/GetExtra.local_time` plus elapsed time.
The village indicator and Accept controls use per-delivery status from
`/lobby/V2_GetSupplyInst`. The schedule labels come from
`/reference/V2_GetSupply`.

When the server clock passes `activity_refresh_utc`, the client requests
`/supply/Refresh` and updates the statuses. Fixture World uses 0 for
unavailable, 1 for claimable and 2 for collected. The world rechecks the
window and previous claims on `/supply/ActivityReward`.

Fixture World uses PV's projected UTC boundaries and a shifted gauge clock.
The daily sign-in calendar stays on UTC. Signing in again refreshes a
cached gauge after a zone or daylight saving change. A long-running
client may show an old gauge until it requests GetExtra again.

## Acceptance checks

- Exercise guest registration, a linked guest, a Discord-first account and
  an existing account signing in with a saved token. Check that different
  devices and worlds cannot replace the first flag.
- Race initial selection against a login with a valid region. Race two
  different final choices. Only one write can win in each case.
- Check a repeated button click, a lost response, a relink during a preview,
  a stale menu, an unsupported code and a final change after receipt expiry.
- Compare the profile and social flags after signing in again. Check that
  the same picture and supply schedule remain in place.
- Check export and erasure for both an unset and a locked country.
