# Server selector ordering — 2026-12-13

The separate BlueStacks lab package `com.vshower.prd_sr.pvaccountlab` was pointed at a loopback-only discovery fixture and the real transport shared-key exchange. The original instrumented app and its saved data were not changed. The disposable lab app's previous account state was cleared to reach the selector without login.

The discovery fixture listed server IDs **30, 10, 20**, with English names containing those IDs. `app_srv_name_list` used that same order. ID 30 had state 4 and an explicit `recommend_server` client option; IDs 10 and 20 had state 2. Opening the native title-screen server selector displayed:

| Position | Displayed server |
| --- | --- |
| Top left | ID 30 |
| Top right | ID 10 |
| Second row, left | ID 20 |

Thus the observed row-major UI order matched the response order and did **not** follow ascending server ID. The UI uses a two-column layout; this test did not show language-group headings.

The first case alone did not distinguish server-list parse order from name-list order or recommended-first ordering. Automatic approval review initially blocked the follow-up command. After explicit user approval, the second test completed successfully as recorded below.

The recovered `PVAppServers.hpp` stores encounter order separately from server ID, consistent with the observed result. A complete selector/comparator trace is not available in the reconstruction inspected for this check.

Private first-case evidence: `.tools/server-order/order-a.png`, `.tools/server-order/fixture-a.json`, and `.tools/server-order/run-tydk_jl3/events.jsonl`. Lab APKs, keys and runtime databases remain excluded from Git.

## Second case: independent ordering confirmed

After a cold launch, the discovery fixture provided:

- `app_srv_list` order: **20, 10, 30**.
- `app_srv_name_list` order: **30, 10, 20**, unchanged.
- Explicit `client_option` recommendation: **30**, unchanged.
- Server states: ID 30 remained state 4; IDs 10 and 20 remained state 2.

The title screen still selected ID 30, while the opened selector displayed ID 20 at top left, ID 10 at top right, and ID 30 on the next row. Thus the tested native selector follows **server-list encounter order**, independently of numeric ID, localized-name row order, and recommendation. It uses a two-column row-major layout.

PV can flatten the platform-selected language-group and per-language server ordering into `app_srv_list` without changing stable server IDs. This confirms ordering control, not client support for language-group headings or a new grouping UI.

Private second-case evidence: `.tools/server-order/order-b.png`, `.tools/server-order/before-b.png`, `.tools/server-order/fixture-b.json`, and `.tools/server-order/run-dr8t7cmc/events.jsonl`.

## Server-state indicators

A further fixture presented states 0 through 5 together, with each row named for its exact state value. The observed selector showed:

| `state` | Indicator | New badge |
| --- | --- | --- |
| 0 | No status circle | No |
| 1 | Green / Normal | No |
| 2 | Green / Normal | Yes |
| 3 | Red / Crowded | No |
| 4 | Green / Normal | No |
| 5 | Grey / Maintenance | No |

State 4 also supplies the parser's recommendation candidate when no explicit recommendation option already exists. The explicit option can keep preferred-server selection separate from presentation status. State 0's lack of a marker does not establish an intended operational meaning; do not use it as an invented offline state. This probe establishes visual indicators, not whether each state prevents server entry or whether undocumented values encode other combinations.

The restored management model should recognize these as enumerated wire states rather than assuming independent “crowded” and “new” flags. Any richer internal fields need a defined projection to one supported state. Server health, administrative maintenance, recommendation and display order remain distinct platform decisions.

Private state-probe evidence: `.tools/server-order/states.png`, `.tools/server-order/fixture-states.json`, and `.tools/server-order/run-cip48_5a/events.jsonl`.
