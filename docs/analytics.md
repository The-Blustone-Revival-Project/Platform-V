# Logging and optional analytics

Platform-V writes structured JSON to stdout. Basic Docker logs work without any
monitoring containers:

```sh
docker compose logs --since 30m --tail 200 accounts
```

The optional Grafana/Loki/Alloy overlay adds a provisioned **Blustone Platform-V**
dashboard. It is operational analytics, not a player-tracking system. PV does not
depend on the collector, database or dashboard; losing monitoring never blocks
login. Loki receives logs asynchronously through Docker, outside the request path.

## Log controls and privacy

| Setting | Default | Meaning |
| --- | --- | --- |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error`. Dashboard request/activity panels require `info` or `debug`. |
| `LOG_SUMMARY_INTERVAL` | `60s` | Cumulative process counters and active-request snapshot. `0` disables summaries; otherwise 1 second through 24 hours. |
| Docker local logs | 10 MB × 3 files/container | Rotation is independent of Loki retention. |
| Loki retention | 168 hours | Edit `analytics/loki.yaml` and restart Loki to change it. Retention deletion is asynchronous. |

Invalid logging settings stop startup with a fixed configuration error. Changing
Compose environment settings requires recreating the account container. `debug`
does not enable payload logging.

`http_request` records the listener (`backend`, `management`, `browser`), normalized
route template, method, HTTP status, duration, response byte count and outcome.
Native account/discovery replies also record their numeric `result_code`; a native
denial counts as a failure even when HTTP status is 200. OAuth cancellation is a
separate outcome. Exports/deletions and Discord callbacks have fixed workflow names.
Unknown paths become `unmatched`, methods outside the normal set become `OTHER`,
and IDs in routes become placeholders. Queries, forms, JSON bodies, returned data,
headers, cookies, IP addresses, PVIDs, Discord IDs, credentials and private links
are not included. The logger also drops unknown attributes and nested objects.
Developers must still keep event names and allowed field values free of secrets.
The Go HTTP server's raw TLS/panic diagnostics are replaced by the fixed
`http_server_error` event because the default text can include network addresses
and panic values. A recovered handler panic is also recorded as a failed request;
these logs deliberately omit raw stack/error text.

Existing specialized events remain available for diagnostics. The dashboard counts
only `http_request` when measuring requests, avoiding double-counting. Service
summaries reset after restart and are not billing or accounting records. Per-player
gameplay statistics are separate from this monitoring system.

The collector selects only `accounts` containers explicitly labelled
`observability.collect=true` **in this Compose project**. Caddy, unrelated projects,
tools and monitoring containers are excluded. Do not add that label to arbitrary
containers: collection forwards their complete Docker log lines. In particular,
Caddy's static access logs can contain URLs and network metadata; they are not
part of this dashboard. Registry audit records remain in the registry database
under their own access controls and retention policy, rather than being exported
to Loki as Discord actor IDs.

## Standalone monitoring

Generate an administrator password file once. PowerShell:

```powershell
./tools/New-AnalyticsPassword.ps1
```

Or Linux/macOS:

```sh
mkdir -p .secrets
(umask 077; set -C; openssl rand -base64 32 > .secrets/grafana-admin-password)
```

The PowerShell helper refuses to overwrite an existing password. Protect this file
like the other deployment secrets and read it locally when signing in; do not put
it in a command line or Git. Grafana consumes this as its **initial** admin password;
changing the file does not rotate the password in an existing Grafana database.

Add the analytics overlay to your normal deployment command. For the minimal PV
deployment:

```sh
docker compose -f compose.yaml -f compose.analytics.yaml --profile analytics up -d --build
```

For a deployment with Natara, player services and static pages, preserve those
overlays and their required environment variables:

```sh
docker compose -f compose.yaml -f compose.natara.yaml -f compose.players.yaml -f compose.web.yaml -f compose.analytics.yaml --profile analytics up -d --build
```

Open **http://localhost:3001** and sign in as `admin` using the password file. The
dashboard is in the **Blustone** folder. `GRAFANA_PORT` changes the loopback port;
3001 avoids Transport's default 3000. Remote operators should use an SSH tunnel
or their authenticated infrastructure. Grafana is not bound to a public interface;
Loki and Alloy expose no host ports. Native API/mTLS boundaries are unchanged.

On Linux, set `DOCKER_GID` to the numeric group owning `/var/run/docker.sock` if
needed. Alloy runs as UID/GID 473 with that supplemental group. Docker Desktop's
Linux engine is also supported; Windows containers are not supported by this setup.

Alloy needs Docker API access. **A read-only socket mount does not make that API
read-only**; treat the collector as a privileged operational component. Keep its
image/configuration under operator control. Do not publish the Docker socket or
the collector's internal UI.

## Reuse Transport's Loki and Grafana

On the same Docker engine, run one Loki/Grafana pair and a PV-specific Alloy
collector. Transport's existing collector continues selecting its own project;
the PV collector selects only PV, avoiding duplicate ingestion. Do not combine
the standalone and shared PV analytics overlays.

1. Create a private shared network once:

   ```sh
   docker network create --internal blustone-monitoring
   ```

2. From the **Transport** repository, add PV's small network overlay to your
   existing Transport deployment command. Replace the last path with the actual
   PV checkout path. Keep the same Transport project name used in production:

   ```sh
   docker compose -f compose.yaml -f compose.analytics.yaml -f ../platformv/analytics/transport-network.yaml --profile analytics up -d
   ```

   This attaches Transport Loki to the network with the alias `transport-loki`;
   it does not change Transport source/configuration files or expose a port.

3. From **Platform-V**, add the shared overlay to the PV deployment:

   ```sh
   docker compose -f compose.yaml -f compose.analytics.shared.yaml --profile analytics up -d --build
   ```

   Retain your normal Natara/player/web overlays as applicable. No PV Grafana
   password is needed in shared mode because no second Grafana is started.

4. In Transport Grafana, import
   `analytics/grafana/dashboards/platformv.json` and select the existing Loki
   datasource in the dashboard's **Loki datasource** selector. Standalone PV uses
   `platformv-loki`; shared Grafana normally uses Transport's datasource instead.

`MONITORING_NETWORK` can change the network name; use the same value in both
projects and the network-creation command. `COMPOSE_PROJECT_NAME` (or Compose
`-p`) must match each actual deployment: Compose supplies it to the collector for
project filtering. Sharing a Loki store also shares its log retention and access
boundary. This configuration is for one trusted operator; it is not multi-tenant
partner isolation. On separate hosts, provide a separately secured log-ingestion
path rather than publishing this unauthenticated private Loki port.

## Dashboard interpretation

The dashboard covers request volume, latency, HTTP/native failures, guest/login
outcomes, Discord callbacks, PV privacy operations, registry changes, health probe
results, Natara delivery acknowledgements, process counters and housekeeping.

Two charts default to the last 24 hours. Each bar counts events during the
preceding interval. The legend totals the displayed intervals.

- **New accounts** counts successful guest registrations and Discord-first signups.
- **New accounts linked with Discord** counts first links, including existing
  guests at the time they link. Discord-first signups appear on both charts.
  Adding the two totals would count those signups twice.

PV logs a positive `account_created` or `discord_linked` event only after
the corresponding database transaction commits. Repeat logins, retries using stale
proof and offline imports add nothing. The charts measure activity, so a later
deletion does not subtract a signup. Periodic service summaries contribute
zero to each chart so quiet intervals show a baseline. If summaries are
disabled, quiet intervals appear as gaps. Gaps also cover missing telemetry
and the time before these fields were introduced.

Request panels count attempts. Transport-cached replay responses
do not reach PV. Known Natara idempotent replays are excluded from the privacy
operation graph. A successful deletion request can still await durable cross-store
cleanup; worker failures have a separate panel. Health probe readiness does not
replace the registry's effective maintenance state and hysteresis. A delivered
notification acknowledgement is not proof a player read it. No gameplay metrics,
player cohort tracking, distributed traces or alert delivery are included.

An empty panel means no matching logs in the selected time range, not necessarily
zero activity. Check the datasource, time range, collector status and `LOG_LEVEL`.

## Storage and stopping monitoring

Loki chunks/indexes, Alloy collection positions, and Grafana settings each use
their own named volumes. The seven-day retention is a time limit, **not a hard
disk quota**. Size the Docker data disk and watch its usage; a noisy service can
fill a small disk sooner. Monitoring containers also have 10 MB × 3 Docker log
rotation. Authentication-failure bursts are still logged, so infrastructure request
limits remain useful.

To stop a standalone stack without stopping PV:

```sh
docker compose -f compose.yaml -f compose.analytics.yaml --profile analytics stop alloy grafana loki
```

In shared mode, stop only PV's `alloy`. Keep account containers labelled if you
intend to resume collection; Docker rotation limits how much old data remains
available. Loki outages, collector restarts or exhausted disks can lose logs;
this is diagnostic storage, not a guaranteed delivery or audit system. Avoid
`docker compose down -v` on the PV project: it also deletes account volumes.

## Optional device analytics

[Device analytics](device-analytics.md) implements separate pseudonymised collection,
configurable completed reporting periods/minimum counts, and a read-only aggregate
reporter/dashboard. It never writes device observations to Loki. Operational
request/error diagnostics remain available in real time.

## Component licensing

Repository-authored monitoring configuration/dashboard code uses GPL-3.0-only,
like the service. Grafana OSS and Loki are separate AGPLv3 components; Alloy is
Apache-2.0. Their upstream licenses and source obligations still apply to the
images, particularly when redistributing modified versions. The optional overlay
does not copy their source into this repository. Images are pinned to the same
versions as Transport for operational consistency; update and verify those pins
as part of routine dependency maintenance.
