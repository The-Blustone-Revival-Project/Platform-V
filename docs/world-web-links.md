# World-specific web pages

Each server record optionally stores `web_links` with these owner-editable keys:

| Key | Purpose |
| --- | --- |
| `notice` | World news |
| `community` | World community |
| `tip` | World guides |
| `help_desk` | World support information |
| `customer_service` | World support destination, with PV fallback |

An owning Server Owner or PV Owner manages these through the existing private
Natara server API. No public client management route is added. Elevated owners
cannot edit another owner's records. These fields do not override platform terms,
privacy, login, My Info or maintenance URLs.

## Natara calls

- `POST /internal/natara/v1/servers`: include optional `web_links` alongside the
  existing required registration fields.
- `GET /internal/natara/v1/servers/{id}`: read `data.server.web_links` and ETag.
  Missing `web_links` means no world overrides are stored.
- `PATCH /internal/natara/v1/servers/{id}`: change individual keys without erasing
  the others. A nested `null` removes an override; omit a key to preserve it.
- `GET /internal/natara/v1/servers`: includes these fields in accessible records.

For example, PATCH the owned server with:

```json
{
  "web_links": {
    "notice": "https://world.example/{locale}/news.html",
    "community": "https://world.example/community",
    "tip": "https://world.example/{locale}/guides.html",
    "help_desk": "https://world.example/{locale}/support.html",
    "customer_service": null
  }
}
```

This clears the world's customer-service override, enabling the PV fallback.
Use the normal manage mTLS identity, authenticated `X-Discord-User-ID`, quoted
revision in `If-Match`, JSON content type and durable `Idempotency-Key`. Preserve
the exact prepared body and operation ID on uncertain retries. See
[Natara API](natara-api.md) and [OpenAPI](natara-openapi.json).

Only the five keys above are accepted. URLs must be absolute HTTP or HTTPS,
at most 2048 bytes, without embedded user/password credentials or control bytes.
Queries and page fragments are allowed. An empty string is invalid; use nested
null to clear. Top-level `web_links: null` is invalid on PATCH. An empty object
preserves existing links. Registration can omit the object or use null for no overrides. Invalid updates are
atomic and return 422 `invalid_web_link` or the existing patch-validation error.
Do not put credentials or private account tokens into URLs. PV stores destinations
but does not fetch them, host the pages or guarantee their availability.

## Login projection and fallback

Successful RegisterGuest and Login responses include all five keys in `url_list`
with empty `param_format`. URLs may contain an explicit `{locale}` placeholder;
PV substitutes the client's page locale (`en`, `ko`, `ja`, `zh-CN`, `zh-TW`),
including native `zh` / `zh-hant` aliases. An unknown language uses English.
URLs without a placeholder are unchanged. This is one destination per key with
optional locale substitution, not an additional per-language registry.

For `customer_service`, priority is:

1. The selected world's stored override.
2. The `customer_service` entry in the platform's current discovery file, if
   configured. It must not require native parameter formatting.
3. The existing localized PV support page under `PLAYER_PUBLIC_URL`, when player
   services are enabled, such as `https://platform.example/en/support.html`.

The pending `/contact` form is not assumed to exist and is not automatically used.
Minimal installations with neither a configured platform URL nor PV browser pages
emit an empty customer-service address. For the other four keys, an unset world
link emits an empty address rather than inheriting another world's destination.

The recovered URL-record parser upserts entries and treats empty addresses as
unavailable. Emitting all five keys prevents stale links surviving a world switch;
merely omitting an unset key would not clear its previous value. Existing
discovery/platform URLs are otherwise unchanged. Logical account-response tests
cover registration, switching worlds, clearing and fallback; this change has not
been accepted on a live native client.

Owned-server exports include these URLs. Account-owner erasure clears them with
the identifying server fields while preserving the numeric reservation. Ordinary
link edits do not clear agreement acceptance or reset health probes.
