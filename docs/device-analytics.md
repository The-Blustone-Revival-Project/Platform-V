# Device analytics

This optional feature counts observed device identifiers at successful guest
registration and PVID/`vs_token` login. It stores one observation per identifier
per reporting period, then releases fixed aggregate breakdowns after the period
closes. Repeated logins do not increase the count. Discovery is not a collection
point: GetBaseInfo contains no device identifier.

The collection is **pseudonymised personal data**, not a promise of anonymity.
Client identifiers can change, be shared or be fabricated. These are observed
identifiers, not verified physical devices or unique players. Operators must
disclose the collection and establish its applicable privacy basis before enabling
it. Collection is disabled unless explicitly enabled.

## Enable and configure

Add `compose.device-analytics.yaml` to your normal PV deployment command:

```sh
docker compose -f compose.yaml -f compose.device-analytics.yaml up -d --build
```

Preserve existing Natara, player, web, signing and networking overlays as needed.

| Setting | Default | Values |
| --- | --- | --- |
| `DEVICE_ANALYTICS_ENABLED` | Off without overlay; overlay defaults to `true` | `true` or `false`. |
| `DEVICE_ANALYTICS_PERIOD` | `month` | UTC calendar `day`, `week`, `month`, `quarter`, `year`; weeks start Monday. |
| `DEVICE_ANALYTICS_MINIMUM` | `20` | 2 through 100,000 distinct observed identifiers per released category. |

The minimum is configurable engineering policy, not an anonymity guarantee.
Periods are calendar windows; a month is not a fixed 30-day duration. On first
deployment **collection waits until the next full window**. Enabling monthly
collection on December 15 begins collection January 1; the first possible report
is February 1. No partial-month results or live device counts are exposed.

Change settings by recreating accounts with the same volumes. An active period
keeps its original schedule and threshold. New settings apply to the next window;
when switching schedules would overlap a previous window, collection waits until
a full non-overlapping window. Published reports are immutable: lowering a setting
does not reveal previously suppressed results. A higher threshold likewise does
not retract already released reports.

The collector stores up to 100,000 observations per period. Missing/placeholder
IDs, malformed or oversized extra data, busy collection and storage timeouts may
skip observations. A 256-entry volatile queue holds only a cloned device ID,
coarsened attributes and transient timing needed to reject late jobs; it never
retains the original login form. Queued jobs are not durable and are lost on
shutdown/crash. Collection is best-effort and does not turn a successful login
into an error. Empty data is not equivalent to zero users.

## Fields and release rules

Only five independent, broad dimensions are retained:

| Dimension | Categories |
| --- | --- |
| OS family | Android, iOS, other. |
| Manufacturer family | Recognized Apple/Samsung/Google/Xiaomi/Oppo/Vivo/Huawei/Sony prefixes; otherwise other. |
| Language | Native en/ko/ja/zh/zh-hant; otherwise other. |
| Screen class | Short edge below 720, 720–1079, 1080 or more; otherwise unknown. |
| Network class | Wi-Fi, cellular, unknown. |

Model-prefix recognition is deliberately conservative and may classify models
such as vendor-specific codes as other. Exact model names, OS versions, locale,
resource/app versions, resolution, arbitrary extra fields and raw identifiers are
discarded. First accepted observation wins within a period. No per-login event
history or exact observation timestamps are stored.

Every nonempty category in a breakdown must meet that period's minimum. If one
does not, **the entire breakdown is withheld**, rather than publishing other
categories and an inferable remainder. No separate total or suppressed-cell count
is published. Another eligible breakdown may still be released. There are no joint
attribute tables, account/server filters or arbitrary aggregation queries.
Independent marginals and thresholds cannot eliminate all inference using outside
knowledge; do not describe the resulting publication as formally anonymous.

Each released category has one timestamped datapoint per completed period, not a
new point on every scrape. Suppression produces no row, not a count of zero.

## Storage and retention

The Compose overlay uses three separate volumes:

- `device-collection`: dedicated SQLite, HMAC pseudonyms and AES-256-GCM-encrypted
  broad attributes. No account IDs, credentials, transport IDs or IP addresses.
- `device-period-keys`: independent random 32-byte keys. Domain-separated HMAC
  derivation supplies identity/encryption keys; a new reporting period gets a new
  key. Device pseudonyms therefore do not persist across periods.
- `device-reports`: only approved aggregate rows. The reporter mounts this volume
  **read-only** and receives neither collection nor key volumes.

Do **not back up collection or period-key volumes**, include them in host-volume
snapshots, or ship them to log systems. Back up released reports separately if
desired. Possession of an old key plus an old database snapshot defeats period-key
deletion. Account data export/deletion does not join these observations back to
PVIDs; their disposal follows this short period policy.

The account process checks expiry at startup and once per minute. At closure it
atomically replaces collection rows with an approved-only outbox, destroys the
period key, then publishes to the report database. Publication retries do not
extend raw retention. Corrupt or undecryptable observations lose that period's
report rather than retaining its key. Cleanup is a logical/cryptographic safeguard,
not a claim of physical secure erasure on every storage medium.

If the process is stopped, it cannot perform deletion until restart. Storage
failures can also prevent cleanup; monitor `device_analytics_housekeeping_failed`
and resolve them. To disable collection, set `DEVICE_ANALYTICS_ENABLED=false`
**while retaining the overlay and volume mounts**, then recreate accounts. This
immediately discards incomplete collection and keys while keeping approved
reports. Removing the overlay or stopping the host alone strands its volumes;
dispose of those personal-data volumes explicitly instead.

Optional directory settings for non-Docker deployments are
`DEVICE_ANALYTICS_COLLECTION_DIR`, `DEVICE_ANALYTICS_KEY_DIR` and
`DEVICE_ANALYTICS_REPORT_DIR`. Directories must be disjoint and dedicated to this
feature. Run one account collector per collection database. This is an observation
adapter alongside the SQLite account implementation, not a shared multi-writer
analytics platform.

## Aggregate API and Grafana

The private `device-reports` service listens on container port 8093. No host port
is published. `GET /reports` returns an array containing only released rows:

```json
[{"period_start":"2027-01-01T00:00:00Z","period_end":"2027-02-01T00:00:00Z","period":"month","minimum":20,"dimension":"os_family","category":"android","count":42}]
```

No reports returns `[]`. Queries are rejected (400), unsupported methods return
405, unknown paths return 404 and unavailable storage returns 503. There are no
device/account lookup endpoints. The response contains at most the latest 240
completed period records. The endpoint is for a trusted private reporting network;
it does not provide internet-facing authentication or tenant isolation. Do not add
it to public Transport routes.

For the supplied standalone Grafana deployment:

```sh
docker compose -f compose.yaml -f compose.analytics.yaml -f compose.device-analytics.yaml -f compose.device-analytics.grafana.yaml --profile analytics up -d --build
```

Generate the Grafana admin password first as described in [analytics](analytics.md).
The last overlay installs the pinned Apache-2.0 Infinity datasource plugin 4.0.0,
provisions **PV Device Aggregates**, and adds **Blustone Device Aggregates**. Its
private datasource can see only the aggregate reporter. Existing service-diagnostic
dashboards and Loki retention remain unchanged. Device reports do not enter Loki
or operational stdout logs, so seven-day log retention cannot delete monthly
report history. Blank device panels are expected until a full eligible period
closes. Other reporting tools should use this same restricted aggregate API.

To reuse an existing Grafana, install the same Infinity plugin, connect Grafana and
`device-reports` to a trusted private network, provision/import the datasource and
dashboard from `analytics/device/grafana/`, and select that datasource in the
dashboard. Use an unambiguous reporter hostname if multiple PV deployments share
the network. Update both the datasource allowed-host list and dashboard target URLs
when changing that hostname. This may be combined with [Transport/Loki sharing](analytics.md), but
do not apply the standalone provisioning overlay to Transport's Grafana: it would
replace that instance's provisioning directory. Never mount the collection/key
volumes into Grafana to simplify reporting.

## Operational logging

PV logs the normalized resource revision on validated client discovery requests
for [compatibility reporting](discovery.md#client-resource-versions). Both services
exclude raw forms and other launcher and account inputs, even at debug level. The collector logs only fixed generic failure events, with
no device pseudonyms or attribute values. CDN/proxy logs and backups need equivalent
operator controls. The device reporter is not labelled for Alloy collection and
does not log individual requests. Live operational latency/error reporting remains
separate from these delayed device statistics.
