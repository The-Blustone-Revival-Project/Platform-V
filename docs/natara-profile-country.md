# Profile country and Activity Supply time

## Public profile flag

Guests and linked players open **My Info → Account Information** in the game.
The static account page offers localized names and two-letter codes, a search
box and a preview. The flag is public in every world. New players start with
a neutral banner. A first selection cannot be cleared, but leaves one later
change. The second choice is permanent. Existing choices and limits carry over.
A cached flag may need another sign-in to refresh.

The profile flag never comes from device locale or IP. A native empty string
selects the client's neutral fallback. Country and the change-used bit are
exported and erased with the account. Changing the flag leaves the player's
portrait, guild region, language and fuel schedule alone.

### My Info API

On the account origin, `GET /web-api/me` includes `country_code` (null for
neutral), `country_changes_remaining` (0 or 1) and `supported_country_codes`.
Only offer supported flag artwork. Natara can explain the location of the
picker but has no write access to flags.

After confirmation send `POST /web-api/country` with the existing browser
session and CSRF header. PV requires the account host and exact account
origin. Never supply a PVID. A first selection looks like this.

```json
{"expected_country_code":null,"country_code":"JP"}
```

For a subsequent change, use the code shown in the preview as the expected
value. Success returns `country_code` and `country_changes_remaining`.
The comparison and save use one transaction. An unchanged choice consumes
nothing. HTTP 400 indicates an invalid request. HTTP 409 means a stale
preview (`country_changed`) or a locked profile (`country_change_used`).
Reopen My Info after a conflict or uncertain save. Never auto-retry with
a new expected value.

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

Use Natara's manage certificate, authenticated Discord actor and a fresh idempotency key per confirmed change.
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
  devices and worlds cannot set or replace the flag.
- Check that a locale and automatic time offset leave the flag neutral. Race two
  different final choices. Only one write can win in each case.
- Check a repeated button click, a lost response, a relink during a preview,
  a stale menu, an unsupported code and an expired browser session.
- Compare the profile and social flags after signing in again. Check that
  the same picture and supply schedule remain in place.
- Check export and erasure for both an unset and a locked country.
