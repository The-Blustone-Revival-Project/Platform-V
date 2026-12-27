# Service discovery

`POST /launcher/GetBaseInfo` is implemented by Platform-V and forwarded by transport before key exchange. The backend returns a complete `{result_code, ret_data}` envelope. Discovery does not issue account credentials or mutate the installed resource version.

## Resource and server selection

Discovery echoes the form's decimal `res_ver` as a JSON unsigned integer, including zero. It never compares it with a world's version, returns another world's resource pack, or signals a resource update. After the player selects a server, RegisterGuest/Login returns that world's `new_res_ver` and optional `cdn` URL using the existing account flow. Discovery's echo policy does not waive the requirement that a selected world's resource pack be complete and compatible with the bootstrap resources.

`app_code` must match `servers.json`. `res_ver` is required and must fit uint64; duplicates, fractions, negative values, overflow, malformed form data and query-string parameters are rejected with code 2. Other native launcher fields are accepted without assigning them new semantics. `lang` selects the registry projection (`en`, `ko`, `ja`, `zh`, `zh-hant`); omission defaults to English. Resource versions never pass through floating point. Responses have `Cache-Control: no-store`.

With the Natara registry enabled, every discovery request reads its current catalog: language order, localization, recommended server, maintenance/health, Crowded/New and disabled records use the existing registry rules. No management listener is exposed publicly. Without the registry, the startup `servers.json` order is used, servers are shown Normal, and the first server is recommended. Optional `name` and `description` fields label static records; absent names become `Server <ID>`. Static routing has no live health/maintenance metadata; enable the registry for that functionality.

### Saved accounts and automatic login

Discovery remains shared. In player-service deployments PV resolves the
literal `srv_id=0` on Login after verifying the saved PVID and vs_token.
It uses the player's [preferred world](natara-api.md#preferred-world), then
the most recent recorded login world when no choice was saved. For accounts
without either, PV uses the catalog recommendation for the submitted language
(default English). Visits use second precision. Ties use the lower world ID.

Normal registry admission applies after selection. An offline or disabled
choice does not silently transfer a player to another world. An explicit ID
takes precedence for that login and leaves the saved preference intact.
Guest registration, duplicate fields and unknown nonzero IDs retain their
existing validation. Static-only deployments have no player preference resolver.
See [BlueStacks observations](cold-world-selection.md).

## Configure discovery

Set `DISCOVERY_FILE` to [config/discovery.json](../config/discovery.json). Base Docker Compose enables it and mounts the config directory read-only. Without the environment variable, discovery is disabled (404), preserving deployments that route it elsewhere.

Replace the example public URLs. `pv_url` is the **public transport entry point for PV/account APIs**, never the internal container URL. `url_list` contains public configured services/pages. In particular, `maintenance` is a static website URL. `email_login` must reach the optional player-service OAuth listener via infrastructure; its presence does not implement Discord configuration. Infrastructure may use separate account API, web and discovery hosts. Example origins intentionally require operator replacement.

The bounded, validated discovery file is read on every request. Set `maintenance:true` to return outer result code 1002 with the maintenance URL and echoed resource version; `false` resumes normal catalog publication. An empty registry also reports platform maintenance. Registry/config read failures return code 14 rather than advertising a stale online catalog. The file is checked at startup and again per request. Replace the file atomically within the mounted directory to avoid partially written JSON; configuration errors fail closed. Static account/server routing settings remain startup-loaded. Transport route/TLS changes still require an adapter restart.

Example public request (no token required):

```sh
curl -X POST https://discovery.example/launcher/GetBaseInfo \
  -H 'Content-Type: application/x-www-form-urlencoded' \
  --data 'app_code=_SR&res_ver=1634683&lang=en'
```

Normal responses have outer code 1. `ret_data` includes the echoed `res_ver`, `pv_url`, country/platform defaults, `url_list`, `app_srv_list`, `app_srv_name_list`, `client_option`, `sns_list:[0]` (web sign-in), and empty `hash_tag`. This implementation does not initiate app upgrades; `forced_update` is zero. A successful empty/nonempty resource-version echo is not a full gameplay or resource-download acceptance test.

## Connect transport and PV in Docker

Transport's [routes.platformv.json](../../blustone-transport/config/routes.platformv.json) registers discovery first with:

```json
{"path":"/launcher/GetBaseInfo","backend":"platform","protected":false,"response":"envelope","replay_guard":false}
```

`envelope` preserves PV's result code instead of nesting another success wrapper. Discovery precedes key exchange, so it is unprotected and **must not have replay guard enabled**. Replay guard needs a verified transport context and could cache obsolete maintenance/catalog data. Guest registration remains protected and explicitly replay guarded; account Login remains protected and unguarded. The production route profile retains the documented groups, but PV currently implements only its documented routes; this does not implement all platform or game operations. Configure the game backend before using it.

Provision PV's accounts server certificate and adapter client certificates from a mutually trusted CA, as described in the README. The server certificate must cover `accounts`, and the PV trust bundle must trust these adapter certificates. The supplied transport profile uses each adapter's existing `/certs/client.crt`, key and CA for the named platform backend. It requires the same TLS 1.3 hybrid policy as the other private services; the public discovery hop remains ordinary client-compatible HTTP behind infrastructure TLS.

Create a shared private network once:

```sh
docker network create blustone-platformv-internal
```

From the PV project:

```sh
docker compose -f compose.yaml -f compose.transport.yaml up -d --build accounts
```

From the transport project:

```sh
docker compose -f compose.yaml -f compose.platformv.yaml up -d --build
```

Add `compose.natara.yaml` and optionally `compose.players.yaml` on the PV command when deploying those features, with their existing required settings. The shared network joins adapters to the private PV `accounts:8090` backend; it does not publish that decoded API on a host port. The transport demo backend remains in its base Compose topology but discovery in this overlay targets PV. Infrastructure still owns public TLS, CDN/firewall routing and load balancing. A CDN can serve a complete static platform-maintenance response, but ordinary online discovery must reflect each request's version and current registry.

## Localized web addresses

The example also includes `rules_service` (Terms) and `rules_privacy` (Privacy)
under `/policies/{locale}/terms.html` and `/policies/{locale}/privacy.html`. The native client looks
up these records and appends `param_format` formatted with its language string.
Our examples use an empty format: discovery has already selected the language
path. All five language paths exist as independent static pages. Missing
translations explicitly display the English policy with a notice; no translation
is implied. These are visibly marked templates, not any operator's active policies.
Replace them with the operator's completed documents before deployment. See
[the policy guide](policies/README.md). Policy pages need no account credentials,
browser API or application JavaScript. Their HTML routes must reach static hosting.

Configured `url_list` addresses may contain `{locale}`. GetBaseInfo replaces it per request with `en`, `ko`, `ja`, `zh-CN` or `zh-TW`, mapping native `zh` and `zh-hant` to the last two. The default login/maintenance entries point directly to independent static HTML files. Addresses without the placeholder are preserved, including externally hosted maintenance sites. `pv_url` remains the service origin. Existing query `param_format` values remain compatible; static-page language comes from its path, not runtime rewriting.


The private Natara [policy-link APIs](natara-api.md#policy-page-links) reuse `rules_service` and `rules_privacy` from this same file, with the same locale substitution. No second URL configuration or policy-page hosting service is needed.

Natara GET `/internal/natara/v1/account/login-url` also reuses `email_login.address` with locale substitution. It omits the native `param_format`, returning the standalone browser sign-in page without minting credentials or an account-linking ticket.

## Client resource versions

The Platform-V dashboard counts validated GetBaseInfo requests by the installed
`res_ver` over the selected Loki time range. The count includes retries, maintenance
and requests that pass input validation before an upstream failure. It measures
requests, not distinct devices or downloads. Earlier logs cannot be backfilled.

Deploy Transport first. It marks synthetic discovery POSTs with
`X-Blustone-Discovery-Probe: 1` and discards any caller-supplied marker.
PV omits the version on probes and invalid forms. A real client reporting zero
still counts. The discovery event stores only the canonical decimal revision
alongside its existing result code and log metadata. No raw form, player ID,
address or device identifier is added. Loki extracts the version at query time.
