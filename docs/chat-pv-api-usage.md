# Platform-V API usage by Blustone Chat

Source review: December 22, 2026. Platform-V working tree after the operator-requested route removals; Chat `f02efcc`.
No deployment, production traffic capture or service configuration change.

## Scope and interpretation

This compares the **37 documented private method/path operations** in the Natara
and service-message contracts against Chat's registered commands, natural-language
action handlers, nickname helpers, connectivity probes and background workers.
Endpoints differing only by query values count once; export/deletion creation
share one POST operation. This is source wiring coverage, not a claim that every
endpoint has been called in production or accepted in a live UI test.

- **Yes (25):** a reachable call is wired into Chat. It still needs its normal
  permissions, a configured PV bridge and the triggering user action/condition.
- **Optional worker (5):** implemented and wired, but opt-in and off by default.
  Two are player notices; three are Chat erasure. Enabling a worker still requires
  the corresponding server-side scope/subscription.
- **No (7):** no current Chat caller found. Some are intentional alternatives or
  APIs meant for other services; others are integration gaps.

Thus **30/37 operations are consumed in code**, including the five optional ones.
This is not a 30/37 functionality-completeness claim: one API can support several
workflows, and some called APIs are only partially used.

## Complete table

`N` below means `/internal/natara/v1`. Paths starting `/internal/services` or
`/internal/accounts` are written in full. All use the private authenticated
HTTPS interface; none should be added to the public Transport catalog.

| Method | API | Used by Chat? | Current call/use or reason absent |
| --- | --- | --- | --- |
| GET | `N/account/login-url` | **No** | New localized account sign-in link; Chat migration pending. |
| GET | `N/policies/terms` | **No** | New policy-link API; Chat integration pending. |
| GET | `N/policies/privacy` | **No** | New policy-link API; Chat integration pending. |
| GET | `N/me` | **Yes** | Permission checks and /platform role action. |
| GET | `N/principals` | **Yes** | Administrator list; Discord display names are resolved separately. |
| PUT | `N/principals/{discord_id}` | **Yes** | Elevate/demote a principal, with confirmation. |
| GET | `N/servers` | **Yes** | World list, ownership checks and registry ETag reads before mutations. |
| POST | `N/servers` | **Yes** | Register a world. |
| GET | `N/servers/{id}` | **Yes** | World details and read-before-write checks. |
| PATCH | `N/servers/{id}` | **Yes** | Edit owner-configurable world fields. |

| PUT | `N/servers/{id}/disabled` | **Yes** | Disable/re-enable; also used by world-detail controls. |
| PUT | `N/servers/{id}/owner` | **Yes** | Transfer ownership; PV-owner action. |
| PUT | `N/servers/{id}/maintenance` | **Yes** | Start, schedule or clear maintenance. |
| PUT | `N/servers/{id}/crowded` | **Yes** | Set/clear Crowded; PV-owner action. |
| PUT | `N/servers/{id}/new` | **Yes** | Grant/clear New, including scheduling/expiry choices. |
| GET | `N/settings` | **Yes** | Read platform configuration. |
| PUT | `N/settings` | **Yes** | Replace platform configuration with revision checking. |
| GET | `N/catalog` | **Yes** | English catalog and background connectivity checks; language=en is a query parameter, not a separate API. |
| GET | `N/players/me` | **Yes** | Player summary, deletion confirmation PVID and a deliberate actor-less permission probe. |

| POST | `N/players/me/nickname/availability` | **Yes** | Checks proposed names before assignment and LLM review. |
| PUT | `N/players/me/nickname` | **Yes** | Confirmed assignment with review provenance; requires nickname_approve scope. |
| POST | `N/players/me/revoke` | **Yes** | Confirmed sign-out on all devices. |
| POST | `N/players/me/requests` | **Yes** | Creates both export and deletion requests; these are one method/path operation. |

| GET | `N/players/me/requests/{request_id}` | **Yes** | Called while an export is pending. Not a general deletion/service-task progress UI. |
| GET | `N/players/me/requests/{request_id}/export` | **No** | Migration required: normal export now returns the signed package; Chat still calls the retired signed-export route. |
| PUT | `N/players/me/photo` | **Yes** | Copies the current Discord avatar after explicit refresh. |
| PUT | `N/players/{pvid}/freeze` | **Yes** | PV-owner freeze/unfreeze with optional resume time. |
| POST | `/internal/accounts/v1/validate` | **No** | Used by game services to validate PVID/OTP, not by Chat. |
| GET | `N/players/me/notifications` | **Yes** | Read notification preferences before showing/toggling controls. |
| PUT | `N/players/me/notifications` | **Yes** | Saves preference toggles; current UI clears server_ids to the default selection behavior. |
| POST | `N/notifications/claim` | **Optional worker** | Notification worker; NATARA_NOTIFICATIONS_ENABLED=1. |
| POST | `N/notifications/ack` | **Optional worker** | Acknowledges delivery/refusal/retry; same notification-worker opt-in. |
| POST | `/internal/services/v1/messages/claim` | **Optional worker** | Erasure worker; NATARA_ERASURE_ENABLED=1 plus explicit subscription. |
| POST | `/internal/services/v1/messages/ack` | **Optional worker** | Completed/retry/blocked outcomes; same erasure-worker opt-in. |
| POST | `/internal/services/v1/messages/renew` | **Optional worker** | Long-running erasure lease renewal; same erasure-worker opt-in. |
| POST | `N/service-messages/list` | **No** | PV queue-review API exists, but Chat has no action/menu/tool calling it. |
| POST | `N/service-messages/resolve` | **No** | PV supports resume/cancel, but Chat has no action/menu/tool calling it. |

## Important gaps and partial use

1. **Queue administration is not exposed in Natara.** The erasure worker can
   process and acknowledge jobs, but the PV-owner APIs for listing and resolving
   blocked work have no Chat UI/tool yet. Handling a job is different from
   administering the queue.
2. **Deletion progress is not followed in Chat.** Individual progress is polled
   only inside export preparation; deletion reports the initial `pv_status` and
   does not poll ongoing Chat/game task completion or present the new
   `service_messages` status array. Bulk request listing was deliberately removed;
   any progress UI must retain the ID returned by request creation.
3. **Export route migration is required.** Chat at the reviewed commit still
   calls `/signed-export`, which PV has removed. Change that download path to
   `/export`; keep attaching the entire `data` object. Every new export is signed
   and readable; no unsigned fallback exists. A historical unsigned snapshot
   returns 409 `export_signature_unavailable`; create a new snapshot.
4. **Notification preference scope is limited by the UI.** GET and PUT are used,
   including maintenance-reminder toggles when returned, but current edits clear
   `server_ids`; there is no explicit per-world subscription picker. Do not infer
   full field coverage merely from endpoint coverage.
5. **PVID/OTP validation is intentionally a game-server responsibility.** It does
   not need a Chat caller.

## Removed on the operator's instruction

These are no longer available and are excluded from the 37-operation inventory:

| Removed API | Retained workflow |
| --- | --- |
| DELETE `N/servers/{id}` | PUT `N/servers/{id}/disabled` for explicit disable/re-enable. |
| PUT `N/players/me/display-name` | Reviewed PUT `N/players/me/nickname`. |
| GET `N/players/me/requests` | POST creates a request; retain its ID for owner-scoped GET `N/players/me/requests/{request_id}`. |


## Public/browser/native flows are separate

These do not belong in the 37-operation private-integration denominator:

| PV surface | Directly called by the Chat process? | Expected consumer |
| --- | --- | --- |
| `/launcher/GetBaseInfo` | No | Native client discovery. |
| `/v2/account/RegisterGuest`, `/v2/account/Login` | No | Native account flows through Transport. |
| `/account/ConfirmNickname`, `/account/Unregister`, `/pv_account/get_token` | No | Native client/account-web ticket flow through Transport. |
| `/web/login`, `/web/account`, `/oauth/discord/start`, `/oauth/discord/callback` | No direct worker call | User/browser login flow. Chat offers its configured account-page link; the browser handles OAuth. |
| `/web-api/*` | No | Account-page JavaScript/browser self-service. |
| `/profiles/*`, `/exports/signing-key`, `/support` | No direct API call found in Chat's PV client | Asset/profile consumers, export verification and web navigation as applicable. |
| `/healthz`, `/readyz` | No direct PV-client call found | Infrastructure/health checker. Chat's PV monitor uses catalog and an expected actor-less player-summary rejection instead. |

Chat also fetches the public **Service Health** JSON report. That is another
service's API, not a Platform-V endpoint. Discord API calls, OpenAI calls and
artwork/CDN links are excluded from this PV inventory. Unimplemented/retired
account routes such as BindSNS, Unbind and push-token registration are not falsely
counted as available PV implementation here.

## Evidence

- [Chat operation maps and dispatch](https://github.com/The-Blustone-Revival-Project/Blustone-Chat/blob/f02efcc/pv_commands.py):
  `ACCOUNT`, `SERVERS`, `PLATFORM`, `CHAT_ACCOUNT`, `add_pv_commands`,
  `check_chat_nickname`, `save_nickname`, `fetch_export`, `PVClient.monitor`.
- [Chat worker wiring](https://github.com/The-Blustone-Revival-Project/Blustone-Chat/blob/f02efcc/discord_service.py):
  optional `NATARA_ERASURE_ENABLED=1` / `NATARA_NOTIFICATIONS_ENABLED=1` workers.
- [Notification worker](https://github.com/The-Blustone-Revival-Project/Blustone-Chat/blob/f02efcc/player_notifications.py)
  and [erasure worker](https://github.com/The-Blustone-Revival-Project/Blustone-Chat/blob/f02efcc/chat_erasure.py):
  claim/ack plus erasure lease renewal.
- [PV Natara contract](natara-openapi.json),
  [service-message contract](service-messages-openapi.json),
  [registry handler](../internal/registry/http.go),
  [player handler](../internal/player/http.go) and
  [service-message handler](../internal/player/service_message_http.go).

No Chat code was changed by this review or the PV route removals. Its unrelated local attachments were
left untouched. This review identifies integration work; it does not implement
missing callers or enable background workers.

The separate GET `/players/me/requests/{request_id}/signed-export` was subsequently removed. Its signed response is now delivered through normal `/export`. Chat migration is pending in its own project.

Two policy-link reads and one account-login-link read were added after the Chat source review. They are currently unused by Chat and bring the private inventory to 37 operations (30 consumed, seven without callers).
