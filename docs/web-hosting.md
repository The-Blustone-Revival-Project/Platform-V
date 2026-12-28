# Static account pages and maintenance

The website is a collection of static HTML, CSS and JavaScript files in `web/site`. No frontend build or application server is needed to publish it. Caddy is an optional portable file server and reverse proxy. PV handles browser authentication, OAuth, account data and mutations; it does not render the account pages.

## Pages

| Path | Purpose |
| --- | --- |
| `/{locale}/login.html` | Explains Discord sign-in, including the client's Email Sign In label. |
| `/{locale}/account.html` | My Info: name/photo, statistics, guest linking, PV export and confirmed deletion. |
| `/{locale}/complete.html` | Fetches a one-use native callback result and returns it through the bridge. |
| `/{locale}/export.html` | Redeems a five-minute, one-use PV-only export link. |
| `/{locale}/support.html` | Operator account-support contact. |
| `/{locale}/maintenance.html` | Static localized Midgard maintenance page, independent of PV availability. |

`locale` is `en`, `ko`, `ja`, `zh-CN` or `zh-TW`. Each of the **30 canonical HTML files** is an independent document: wording, headings, accessibility labels, layout and runtime message templates are present in the file. They are not generated or translated on page load, and there is no requirement to keep their markup identical. Shared scripts still require the documented element IDs for enabled features. Locale-specific typography/line breaking is in `site-assets/locale.css`; each page may add its own styling. Dates and numbers use that document's declared language, not the browser's default.

Login, My Info, support and maintenance offer explicit language links. Completion and private-download pages keep the language selected by the originating flow without navigation that could discard a one-use result/capability. Unprefixed account pages, `/index.html`, and `/maintenance/{locale}/` remain English or corresponding-language compatibility copies; new links use canonical locale-prefixed URLs.

The account palette uses navy `#0b1020`, blue `#74b9ff` and mint `#b8f2e6`, with locally served assets and system fonts. My Info adds its own bright sky-blue, pink and gold palette with white cards in `site-assets/account.css`; the other account pages retain the original dark palette. `web/site/config.json` is public configuration, never a place for secrets. `apiBase` is deliberately restricted to `/web-api` for same-origin operation. Account support comes from PV's `SUPPORT_CONTACT`; the maintenance community link has its own configuration.

## One public origin

Use the same HTTPS origin as `PLAYER_PUBLIC_URL`, such as `https://accounts.example.org`, for the pages and browser API. Route these paths to PV's public HTTP listener (`accounts:8092` inside Docker):

```text
/web/*
/web-api/*
/oauth/*
/profiles/*
/exports/signing-key
/support
```

Everything else comes from static storage or Caddy. Do not proxy native `/account/*`, `/v2/*`, Natara or credential-validation APIs through this web server. Native account routes still use protected transport; the management listener remains mTLS/private. Browser endpoints use ordinary HTTPS and session/CSRF protections, not the native encryption envelope.

With Azure Storage and Front Door, upload **only the contents of `web/site`**, retaining directory structure. Configure those dynamic routes to your PV origin and static routes to storage. Set response security/cache headers equivalently to `web/caddy/Caddyfile`. Disable caching for all dynamic account routes, cookies, OAuth responses and exports. Do not forward cookies to the storage origin or log OAuth/linking query strings, cookies, request bodies or completion responses. No Azure SDK, account or deployment tool is required by this repository.

Discovery URL-list addresses support an explicit `{locale}` placeholder. The supplied configuration uses `https://accounts.example.org/{locale}/login.html` and `https://accounts.example.org/{locale}/maintenance.html` (replace the sample origin). GetBaseInfo substitutes the native request language without mutating shared configuration; custom addresses without the placeholder are unchanged. Native `zh` maps to `zh-CN`, and `zh-hant` to `zh-TW`.

Account login responses advertise `/web/login?app_code=%s&market=%d&lang=%s` and `/web/account?web_token=%s&sns=%s&lang=%s`. These authenticated/bootstrap routes redirect to the selected static language after validating any ticket; the native Login form itself does not have an explicit language field. Unknown/absent web language defaults to English. OAuth attempts and browser sessions retain the chosen locale through completion and export handoffs. A static page sends `X-Page-Language` on its authenticated browser API requests so an explicit language switch changes presentation without changing identity or authorization.

## Docker/Caddy

After configuring the account, registry and player prerequisites:

```powershell
docker compose -f compose.yaml -f compose.natara.yaml -f compose.players.yaml -f compose.web.yaml up -d --build
```

The web image uses Caddy 2.11.9 Alpine and copies only the static site and Caddyfile. It listens on container port 8080, published at `127.0.0.1:8088` by default. `WEB_BIND` and `WEB_PORT` control host publishing. TLS terminates at your infrastructure/CDN; configure `PLAYER_PUBLIC_URL` to that external HTTPS origin. An HTTP localhost preview can render pages, but production authentication requires HTTPS because browser cookies are Secure and host-only. There is no insecure-cookie toggle.

The web container has no startup dependency on accounts. `/maintenance/` remains available while the API is unavailable. Caddy never substitutes maintenance HTML for a failed API call: callers receive an error response. Changing the static page alone does not declare maintenance; configure the discovery maintenance flag and URL separately.

The container uses a read-only filesystem, ephemeral Caddy data/config paths, dropped capabilities and bounded Docker logs. Basic static access logs go to stdout. Sensitive dynamic paths are excluded; generic Caddy HTTP error logs are also excluded because they can contain full request URIs. PV emits credential-free `browser_request` records with a known route label, method, status and duration; use those for dynamic request diagnostics. Keep infrastructure logs subject to retention policy and equivalent redaction.

## Browser flows and API

### Transport browser sessions

Set `WEB_TRANSPORT_ENABLED=true` with Transport’s `web_host` set to the account hostname. The adapter certificate needs the private session service’s `web` and `binding:platform` grants. The account backend must trust that exact identity. Preserve Host and cookies. Route `/web/account` and the bound browser operations below to the adapter. Direct requests cannot supply trusted session headers.

| Setting | Default | Purpose |
| --- | --- | --- |
| WEB_LOGIN_TTL | 168h | Absolute lifetime of the cached native launch |
| WEB_ELEVATED_TTL | 10m | Time from native issuance to allow link, flag, export and deletion |
| WEB_BROWSER_TTL | 10m | Non-sliding PV browser cookie lifetime |

Choose whole seconds from one minute to 31 days. Browser and elevated lifetimes are capped at one hour and cannot exceed the login lifetime. The standalone default with the adapter disabled retains one-use native tickets. Do not enable only one side of the integration.

Transport verifies a secure, host-only device cookie on reuse. PV stores the login generation and family digest, checks account eligibility on each request and issues a fresh `__Host-pv_web` session on each successful open. Only the latest opening for that grant is active. Opening again cannot extend elevated privileges. The page may still show statistics and allow sign-out until the earlier of account invalidation, Transport expiry or the absolute deadline. Losing cookies requires a fresh native launch. Never log query strings, cookies, private headers or response bodies. Independent OAuth callbacks, completion sessions, guest recovery and one-use download redemption remain separate.

| Method/path | Contract |
| --- | --- |
| `GET /web-api/support` | Public operator support contact. |
| `GET /web-api/me` | Own PVID, display name, photo URL, link state, statistics, current visited-world names (when available), expiry, support contact and CSRF token. No game credentials. |
| `POST /web-api/country` | Choose a flag for the signed-in account. See [My Info country fields and confirmation](natara-profile-country.md). Guests and linked players use the same account origin. |
| `POST /web-api/link` | Returns a one-use same-origin OAuth authorization URL for the authenticated guest. |
| `POST /web-api/complete` | Returns and consumes the native bridge result. It may contain a `vs_token` for initial Discord sign-in; never log or persist this response in browser storage. |
| `POST /web-api/export` | An empty JSON object prepares a signed platform ZIP. A private Discord request ID in `request_id` retrieves a completed combined ZIP for its authenticated owner. Each flow returns `download_url`, `expires_at`, `scope`. No partner request or email is created. |
| `POST /web-api/export/redeem` | JSON `{ "ticket": "..." }`; requires the private one-use capability, not the original browser session. Returns a signed ZIP attachment. |
| `POST /web-api/cancel-deletion` | From the support page, send JSON `{"code":"…"}` with the guest recovery secret before the deadline. |
| `POST /web-api/delete` | JSON `{ "confirm_pvid": 123 }`; must exactly match the authenticated account. Performs the same durable deletion policy as native Unregister. |
| `POST /web-api/logout` | Ends this web session only, without revoking game credentials. |

All POSTs require an exact `Origin: PLAYER_PUBLIC_URL`. Session-authenticated POSTs also require `X-CSRF-Token` from `/me`; use JSON content type. Export redemption is instead authorized by its opaque capability. There is no CORS allowlist or third-party cookie dependency. Successful JSON data is returned directly, without the native envelope. Errors have `{ "error": "code" }` and appropriate HTTP status (400/401/403/404/405/409/410/503). No query parameters are accepted on browser API routes. Apply infrastructure request limits to public routes, especially OAuth and capability redemption.

Initial Discord sign-in completes with native action 1. Guest linking preserves the PVID/history, rotates the guest credential once, then completes with **My Info action 7 (logout)**. The page explains that the player must return to title and sign in using Discord. This avoids leaving the client with an invalid old credential. Do not replace this with action 2: the recovered My Info handler can skip updating credentials when PVID is unchanged. Real APK acceptance of the new page/bridge flow is still required.

Deletion requires two steps. Open the destructive panel, then type the PVID and submit. The API independently validates confirmation and account ownership. Last-PV-owner deletion is blocked. Access stops immediately. See [deletion grace and recovery](player-services.md#deletion-grace-period) for deadline, cancellation and downstream dispatch.

Direct My Info snapshots exclude game-server data. A previously requested combined archive can include it. A guest need not link Discord or supply email. The private download link places its capability in the URL **fragment**, which is not sent in HTTP requests; the static download page removes it from the address bar and sends it in a POST body. It can be opened in another normal browser. It expires after five minutes, is consumed once atomically, and becomes unusable after account revocation/deletion. Preparing another export invalidates this account's earlier link. A transfer failure after redemption requires preparing another export. The link is sensitive: anyone holding it can redeem it before expiry. The page clearly warns about this. No import is provided.

## Maintenance provenance and customization

The maintenance site is plain, directly editable HTML/CSS/JavaScript in `web/site/maintenance`. Its existing illustration, animation, five translations and reduced-motion behavior are preserved. The original project at `P:\Blustone\Maintenance` is unchanged. No Vite configuration, build dependencies, duplicate artwork or import script is included here.

```text
maintenance/
  index.html
  config.json
  ASSETS.md
  LICENSE
  en/index.html, ja/index.html, ko/index.html  # compatibility copies
  zh-CN/index.html, zh-TW/index.html
  assets/
    main.js
    styles.css
    frame-1.png ... frame-4.png
```

Edit each `web/site/{locale}/maintenance.html` directly for its wording, layout, timer messages and accessibility. The compatibility copies under `maintenance/` are also plain HTML. No translation dictionary or JavaScript heading/title rewrite remains. Static messages and the first artwork frame display with JavaScript disabled. Shared `maintenance/assets/main.js` updates only the live numeric timer, animation frames, configured URLs and visibility of prewritten count-up/countdown/status labels. `styles.css` supplies the common illustration layout; locales can customize it independently. No bundler or build command is required. Keep the GPL license and artwork provenance with redistributions.

The real maintenance count-up from **2023-07-07** is preserved in `config.json` and the JavaScript fallback. Runtime configuration also controls animation speed, community link and optional promotional links. Caddy uses `no-cache` (revalidation) for stable asset filenames and a short cache lifetime for maintenance HTML/config. Configure the same policy at your CDN; do not mark these assets immutable. Previously cached hashed assets may remain until expiry, but updated HTML references only the new stable names.

Rebuild the Caddy image after editing static files, or upload the changed files directly to static storage. The Node/Playwright package under `web` is optional test tooling shared with the account pages, not a maintenance build dependency.

## Verification

Run Go tests with `go test ./...` and `go vet ./...`. For browser checks, install optional test tooling using `npm ci --prefix web` and `web/node_modules/.bin/playwright install chromium`. Start Caddy against `web/site`, then set `WEB_TEST_URL` to that local origin and run `npm test --prefix web` and `npm run test:locales --prefix web`. `tools/test_web.cjs` uses explicit synthetic API fixtures to verify layouts and native bridge serialization; the real browser API authorization/SQLite logic is covered by Go tests. Test artifacts default to ignored `.tools/web-preview`.

An opt-in live HTTPS integration runs against the real account service with temporary SQLite stores and a simulated Discord provider:

```powershell
$env:PV_BROWSER_TEST="1"
go test ./internal/player -run TestStaticPagesWithLiveBrowser -v
```

This verifies a Japanese-language flow with Secure cookies, the native ticket bootstrap, CSRF, download in a separate browser, guest linking with the same PVID, completion and confirmed deletion. The self-signed certificate is accepted only by the test browser context; no CA is installed in the OS. Caddy serving/proxy failure behavior is checked separately.

Real Discord authorization/MFA, actual client web-view cookies/bridge, and saving an export from the APK remain operator acceptance checks. Headless Chromium is not a substitute for those checks. See [validation](validation.md).

## Maintenance asset paths and animation checks

Canonical localized maintenance pages and their fallback/alias pages use document-relative static resources and language links. They work both at the site root and under a release-directory prefix without root-level duplicate files or rewrite rules. The shared module resolves images/configuration relative to its own URL.

The animation retains four image layers for each background region, changes only visibility and skips initially failed frames. It never reassigns an image source on animation ticks. This avoids cache-eviction reload/cancellation loops inherited from the earlier shim implementation. Motion-preference changes share one initialization promise and cancel stale starts; the no-JavaScript HTML still displays its first background image.

Run `npm --prefix web run test:maintenance`. The regression covers all eleven maintenance documents at both hosting depths, styling, images, timer, locale navigation and animation. It also clears the browser cache, forces garbage collection, makes subsequent image requests fail, and verifies zero post-load frame requests. Set `MAINTENANCE_SOAK_SECONDS=90` with `test:maintenance:soak` for an extended check. The routine fast test reproduces the cache-loss condition without waiting for a browser's natural eviction interval.

These checks cover maintenance pages; do not assume that they validate every account page under an arbitrary prefix. Always inspect the actual published URL after deployment as well as verifying uploaded file hashes.


## Search indexing of account flows

Login, My Info/linking, completion and export pages include static
`<meta name="robots" content="noindex,nofollow">`, in every locale and the English
compatibility/root copies. This works when those HTML files are hosted directly
in object storage. The portable Caddy configuration also sets `X-Robots-Tag:
noindex, nofollow` on those page URLs and account-flow redirects/API paths. PV sets
the same header on its `/web/*`, `/web-api/*` and `/oauth/*` responses.

Do not disallow these HTML URLs in robots.txt: search engines need to fetch them
to observe noindex and remove already-indexed pages. The directives request search
exclusion; they do not restrict who can visit a page or replace authentication.
Deploy the updated HTML to static storage (including the root index.html), purge
cached page copies at the CDN, and check the actual public response. A Caddy-only
change does not affect files served directly by storage. Do not publish unfinished
policy drafts while uploading account-page changes.

Existing search listings disappear after a supporting search engine recrawls the
updated pages, not immediately. For urgent temporary removal, an authorized owner
can use Google Search Console's Removals tool, with noindex retained for the lasting
change. See [Google's noindex guidance](https://developers.google.com/search/docs/crawling-indexing/block-indexing).


## Separate login and account origins

`PLAYER_PUBLIC_URL` remains the HTTPS origin for My Info, support and exports.
Optional `LOGIN_PUBLIC_URL` selects a separate HTTPS origin for standalone sign-in
and Discord OAuth; by default both use PLAYER_PUBLIC_URL. DISCORD_REDIRECT_URI
must equal LOGIN_PUBLIC_URL plus `/oauth/discord/callback`. Configure discovery's
`email_login.address` with the login origin, preserving `{locale}` substitution.
Policy URLs and maintenance pages can remain on the account origin.

Route login/complete pages and shared static assets to the same storage container
through the login host. Route `/oauth/*` and `/web-api/*` to PV on that host. Keep
My Info/export/terms/privacy pages, `/web/account`, `/web/return`, and the account
browser APIs on the account host. The trusted gateway must supply the original
public Host to PV; the application does not trust arbitrary forwarded-origin
headers. Never expose the private browser listener directly.

Cookies remain Secure, HttpOnly and host-only. Browser sessions bind the configured
origin as well as the credential epoch. My Info POST `/web-api/link` returns an
`authorize_url` and `authorize_origin`; the UI accepts that explicitly authorized
login origin. OAuth runs there with a one-use guest-identity handoff. Its callback
returns through PLAYER_PUBLIC_URL `/web/return` with a 60-second one-use capability
bound to the original My Info cookie. That endpoint establishes a fresh host-only
account session and preserves native action_type 7 after guest linking. It never
puts credentials into the handoff URL or shares cookies across subdomains.

The shared static config.json may set `accountOrigin` to PLAYER_PUBLIC_URL. On login
and completion pages this directs support/account navigation back to the account
host. It contains no secrets. Infrastructure may redirect historical standalone
login URLs to the login host, but must not move My Info or policy pages there.
