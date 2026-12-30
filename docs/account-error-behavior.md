# Native account error behavior — 2026-12-13

## Current implemented error policy

The review below records historical experiments; this section supersedes their references to unchanged/old production behavior. The account handler uses code 3 for unavailable servers, valid-credential frozen accounts and session admission denials. Failed saved credentials on Login use 2028 (PV_ACCOUNT_INVALID_VS_TOKEN) for both unknown accounts and mismatched tokens. This applies to cold world selection, mail summary preflight and direct login. The synthetic client trial below reached sign-in with 2028. Confirm recovery on a previously stuck device with the actual minimal error payload before treating this as proven across clients. Invalid request fields retain code 2; repository/registry/profile/SNS failures retain code 14. Every logical account error has an object ret_data rather than null. Login errors echo only an unambiguous submitted uint32 PVID (or an actually allocated account ID after issuance), with otp `PV-FROZEN-NO-OTP`, empty server_url and empty url_list. They never return vs_token or an issued OTP. Before a PVID exists, including failed registration, ret_data is `{}`; no account ID is fabricated.

The recovered HTTP transform/classifier passes only success and launcher 1001–1004 into ordinary account data parsing. Code 3 reaches the callback's error branch before login parsing. Therefore code 3 does not guarantee that the APK applies the marker; the marker is defensive typed data if a consumer parses it. Freeze/revocation enforcement belongs to server validation, which rejects stale credentials regardless of client memory. The placeholder must never be stored as an issued credential. No code 1 denial is emitted.

Credential verification now precedes reporting account freeze. Unavailable-server admission occurs before account creation or OTP rotation. Failures after a successful account write (for example a profile/SNS provider outage) can leave that write committed; the response is still a non-success with no usable credential. Registration replay protection is unchanged: it caches the backend result, not a cross-service transaction or rollback. Invalid HTTP methods still use HTTP 405, and unknown routes use HTTP 404.

## Historical investigations

The following observations describe the implementation and fixtures at the time of each experiment.

## Test environment

Used only `com.vshower.prd_sr.pvaccountlab` on BlueStacks `127.0.0.1:5555`, a synthetic account, loopback discovery, real shared-key transport and a private response fixture. The unrelated emulator `emulator-5588`, original app/account data and canonical reconstructed source were not modified. Only the disposable package was cleared initially. A normal web-login response first established saved PVID/vs_token as a positive control; subsequent cases cold-restarted that process without clearing its saved account.

## Observed responses

| Case | Outcome |
| --- | --- |
| Normal code 1 with OTP | Account login accepted and startup/resource loading began. |
| Valid synthetic vs_token, code 1, empty OTP/server_url | The encrypted response was accepted and startup/resource loading still began. No special suspension message was shown. This is not evidence of a clean blocking/frozen-account UI. |
| Same credentials, code 2006, empty OTP/server_url | UI displayed `PV_ACCOUNT_INVALID_CONTENT_SERVER_INFO`. The client issued 212 login attempts over 18.9 seconds without user retry input, then the test was stopped. Do not treat this as a benign suspension response. |
| Discovery marks server 30 with state 5 | The pre-game selector displayed server 30 with a grey Maintenance marker. The fixture account backend remained permissive in this case. Selecting server 20, and then the marked server 30, changed the title's selection without itself generating another account login. This does not establish a working authenticated server switch or recovery from real maintenance. |

The pre-game selector result does not prove or disprove the user's reported restriction after a completed game login: switching/re-entering a game during maintenance without signing in again was not established. The fixture does not implement a full gameplay backend; both successful response cases can stop during resource loading for reasons unrelated to OTP. No inference about later game UI is made from that loading state.

The empty-OTP fixture checked the synthetic vs_token before replying and did not invoke the backend login/OTP issuer for that response. It did not model a complete server-side freeze/revocation transaction. Actual freeze/OTP-validation behavior is separately covered by account-service tests.

## Recovered source findings

Read-only references:

- `D:/code/src/game/PVAccountLoginResponse.cpp`: parses ret_data before checking body success, and forwards the body result code even if OTP is empty. Account persistence requires code 1 and a nonempty manager OTP.
- `D:/code/src/game/PVLoginResult.cpp`: requires a nonzero PVID; an empty incoming OTP returns before setting/replacing OTP or later login fields. Withholding an OTP is not an explicit client-side clear operation.
- `D:/code/src/game/PVOtp.hpp`: the recovered original ResetOTP is a no-op. Therefore stale in-memory OTP is a source-supported concern after a prior successful login. This warm-process case was not separately exercised in the UI test.

## Consequences for the response design

Do not design a special suspended-account page or an automatic maintenance server switch without client evidence. Server-side freezing should preserve vs_token, verify it before treating the account credential as accepted, invalidate any previously issued OTP and issue no usable new OTP. Withholding a new OTP alone must not be relied on to remove an old client-held credential; the authority must reject it.

Separately choose the wire result_code and response shape. Code 1 plus empty OTP proceeds into startup in the tested cold process, rather than showing a clean denial. Current production use of 2006 for frozen/unavailable accounts needs review because the observed client retries it rapidly. A compatible non-null error payload still needs correct PVID/types; inventing an identity for failed guest registration is not an acceptable parser workaround.

## Private evidence

Ignored local files: `.tools/login-errors/error_lab.py`, `run-djrbipt8/events.jsonl`, `empty-otp-initial.png`, `error-2006.png`, `discovery-maintenance.png`, `maintenance-selector-attempt.png`, `maintenance-select-other.png`, `maintenance-select-marked.png`. Logs record code/mode and credential-presence/equality booleans, not credential values. Temporary processes and the test-owned ADB reverse mapping were removed after testing.

## Nonempty invalid OTP follow-up — 2026-12-13

Used the same isolated package and loopback transport with a new private fixture (`.tools/otp-placeholder/otp_lab.py`, run `run-5v5wl0us`). A normal web login established a synthetic account, saved PVID/vs_token and an issued OTP. On a cold restart, the fixture verified those same saved credentials and returned authenticated code 1 with the full preceding login data, replacing only OTP with the test marker `PV-FROZEN-NO-OTP`. Its hyphens put it outside the current issuer's standard Base64 alphabet. The fixture never stores or issues this marker as a valid server credential.

The client accepted the response and advanced to resource loading (99%), with one account login in this observation rather than a rapid login loop. MarkAP followed and received an authenticated code 3 response. MarkAP carries no OTP, so that exchange proves neither marker forwarding nor game rejection behavior. A subsequent normal cold login was used to check continued saved-credential usability.

The recovered parser sets every nonempty OTP via string assignment, supporting replacement of an existing value at source level. Runtime replacement in a warm process remains unverified: the positive-control process was already in resource loading and did not expose the sign-in control when tapped. No native memory mutation or speculative field-offset reader was used. The lab did not reach an OTP-bearing game request, so authenticated game rejection, its UI and retry behavior remain pending. Resource loading also occurs with the valid-OTP control and cannot be attributed to the marker.

Production frozen-account responses were not changed. This result supports the nonempty-marker approach at the login parsing boundary, not complete frozen-account acceptance. Server-side invalidation of the previous real OTP remains essential. Private logs contain only credential-presence/equality booleans; no credential values were printed.

## Login maintenance-page override experiment — 2026-12-13

Read-only source: `PVAccountLoginResponse.cpp` parses `ret_data.url_list` before checking the body result code. `PVUrlRecords.cpp` replaces address/parameter strings for existing keys rather than refusing updates. This supports a login-time override of the stored `maintenance` URL at source level; updating a URL does not itself open a browser.

Isolated BlueStacks tests used only the disposable account-lab package, synthetic credentials, local static pages and loopback transport. Discovery advertised `/pages/platform-maintenance`. Login advertised a different URL in `ret_data.url_list`, with `{url_key:"maintenance", address:"http://127.0.0.1:8080/pages/server-maintenance", param_format:""}` (then `/pages/account-suspended`). Login fixtures checked the synthetic PVID/vs_token, supplied full registration/login-shaped ret_data and a deliberately unusable nonempty OTP. No production handlers were changed.

| Test | Observation |
| --- | --- |
| Discovery outer result_code 1002, platform URL | Opened the platform static page; its GET was recorded and the page was visibly rendered. Positive control passed. |
| Account Login outer result_code 1002, server URL | Returned to the title sign-in screen; no GET for either maintenance page was recorded. |
| Account Login outer result_code 1002, suspension URL | Same title-screen outcome; no suspension-page GET was recorded. |

The launcher maintenance result is therefore not sufficient to open a page when returned from the tested account-login handler. Neither server-specific maintenance nor suspension-page delivery through this response is validated. This does not establish that every possible client path is incapable of opening the updated URL. It distinguishes the source-supported URL replacement from the runtime trigger that is still missing.

Private evidence: `.tools/maintenance-pages/`, runs `run-zmdtamua` (server login), `run-94sp2uoh` (platform positive control and suspension login), screenshots `server.png`, `platform.png`, `suspended.png`. Logs contain paths, result codes and credential equality/presence booleans, not credentials. The unrelated emulator and original app were not used.

An additional short login probe returned 2006 with the suspension URL (`run-5mdsadn3`). One login response was recorded before stopping the disposable app, and no page GET occurred. This short window does not measure retry behavior or establish the final UI. It supplies no evidence that adding the URL makes 2006 open a page. Test services were stopped and the test-owned ADB reverse mapping removed afterward.

## Discovery refresh after rejected login — 2026-12-13

A disposable BlueStacks account-lab process began with discovery showing server 30 as normal (state 4). Its first authenticated account login returned code 1002. At that boundary the private fixture changed the next discovery response to server 30 maintenance (state 5). This separates actual discovery refresh from simply displaying already-cached server information.

In the same native process (PID 5558), tapping Sign In again opened sign-in-method selection, not server selection. Completing the same synthetic web sign-in produced a second account login for server 30 without another GetBaseInfo request. Manually opening server selection still showed server 30 green/normal. Thus signing in again did not refresh discovery or force selection in this tested path.

Manually choosing server 20 and signing in again produced an account login with srv_id 20, still in PID 5558 and still without another discovery request. The fixture intentionally rejected all tested logins; this verifies selected-ID forwarding, not successful gameplay entry. The test began at pre-game sign-in, not an authenticated in-game maintenance interruption. It does not characterize all logout/resume paths or code 2006 behavior.

Private fixture/evidence: `.tools/server-refresh/refresh_lab.py`, `run-k8kqg8kk/events.jsonl`, `second-sign-in.png`, `warm-selector.png`. Only synthetic credentials and the disposable package were used; credential values were not logged. Production handlers were not changed.

Cold restart without clearing app data issued a fresh GetBaseInfo request and received the changed state 5. Manually opening the selector then showed server 30 grey/Maintenance (`cold-selector.png`). Restart therefore refreshed the status in this experiment, but server selection still required the manual title control. Summary: three login attempts in one process used cached discovery; the subsequent cold start fetched the updated list. Test services and the owned ADB reverse mapping were removed afterward.

## Denial result-code and warm OTP checks — 2026-12-13

Used a new isolated synthetic-account lab (`.tools/denial-check/denial_lab.py`, run `run-w7jsw13x`). A normal web login first saved usable PVID/vs_token. Each subsequent cold process used the saved account, with the response fixture checking those credentials before substituting a full login-shaped response and nonempty invalid OTP. No production response policy was changed.

| Wire result_code at account login | Observed result |
| --- | --- |
| 3 | One account login in roughly 47 seconds before the next controlled restart. Visible session-expired/sign-in-again screen with Exit; the UI displayed local Error 2005 / PV_ACCOUNT_INVALID_ACCOUNT even though the recorded wire response was 3. This is not a silent return to server selection. |
| 2005 | 76 automatic login responses over 6.77 seconds between the first and last; screenshot showed the invalid-account toast. Unsuitable for a controlled forced-sign-in denial in this auto-login path. |
| 2028 | Two responses spanning 6.89 seconds; subsequently at the title sign-in screen. This is a credential-invalid code and is not a better semantic explanation of a valid-account freeze or maintenance. This limited observation is not a broad no-retry guarantee. |

Recommendation: authenticated wire code 3 for a deliberate forced-sign-in denial, with correctly typed, non-null login ret_data. This is a restored compatibility choice, not a claim about original server maintenance policy. It deliberately terminates the current app flow; it does not refresh discovery or open a suspension/maintenance page. Previously observed 1002 and 2006 behaviors remain documented above. Native recovery acceptance still needs distinguishing account-login rejection from a later rejected gameplay request.

A standalone C++ warm-state probe compiled the existing recovered `PVLoginResult.cpp`, `PVOtp.hpp` and their real dependencies with D:/code mounted read-only in an existing compiler container. No canonical sources/build trees were written. In one state object: valid synthetic OTP -> empty incoming OTP preserves old value -> nonempty marker replaces old value -> reset preserves marker. PVID/server ID remain correct. All assertions passed. This is executable reconstructed-parser evidence, not native APK memory observation. Probe: `.tools/denial-check/warm_parser.cpp`.

The real SQLite-backed player freeze test now also checks a valid OTP positive control, rejection of the placeholder before freeze, rejection of both previous OTP and marker during freeze, rejection of both after timed resume, and acceptance of a newly issued OTP using the preserved vs_token. Player, account-HTTP and storage tests passed. These establish the parser and authority boundaries separately. They do not establish complete in-game UI recovery: the disposable APK still stops at resource loading before an OTP-bearing gameplay request, and there is no integrated gameplay backend in this lab. Full native warm-game end-to-end acceptance is still pending, not marked complete.

Screenshots: `.tools/denial-check/code3.png`, `code2005.png`, `code2028.png`. Logs contain only credential-presence/equality booleans. The services are temporary; production response behavior is unchanged.

## Native gameplay-control follow-up — 2026-12-13

Attempted to unblock the remaining warm-game acceptance test in the same disposable BlueStacks package. Private fixture `.tools/gameplay-otp/game_lab.py` was derived from the previous isolated harness. Production code, original app, canonical source and the independent emulator were not changed.

The first fresh-account positive control reflected the client's submitted resource version in GetBaseInfo (the client submitted 0), used real account-service successful Login and observed MarkAP, but stopped at the same resource-loading screen without an OTP-bearing game request (`run-st4kg54k`, `control.png`). A follow-up retained valid-login controls and changed MarkAP from authenticated code 3 to authenticated code 1 with an empty object, to eliminate the earlier tracker denial as a candidate cause. Fresh synthetic web sign-in again succeeded and MarkAP returned 1; the app still stopped before gameplay (`run-438ghqan`, `markap-success.png`). Empty-object tracker success itself is only a fixture, not a fully recovered tracker contract.

An intervening cold-run fixture failed account controls (server 0 / unavailable server, followed by credential failures); those runs are not OTP-recovery evidence. The private harness defaulted a submitted server 0 to fixture server 30 in the later probe, and that substitution is logged; it is not a proposed production routing policy. The final successful control used a fresh cleared disposable package and normal synthetic web authorization.

Read-only inventory found recovered resource packs, but the copied reference-server checkout has no configured `config/game-data.json` or `resources/runtime` tree, and no ready local reference-server container image was present. Integrating a matching resource catalogue and functioning game bootstrap is a prerequisite to a full warm-game rejection test. Do not label the already-passing parser/server tests as native end-to-end acceptance. The current outcome is blocked before the target request, not a failed OTP-rejection implementation. No user notifications were sent. Temporary processes and test-owned ADB reverse mapping were cleaned up.

## Final account error-response review — 2026-12-13

Implemented the policy at the top of this document in `internal/httpapi/http.go`, including previously-null malformed-input, registry/storage, profile and SNS error branches. Forced sign-in cases use 3 rather than the retry-prone 2005/2006. Updated account authentication to verify application/vs_token before returning ErrFrozen. Error logs now use the same code as the response, including SNS metadata failure.

Regression tests cover unavailable registration with no Insert call, unavailable login, registry/storage failures, frozen accounts, wrong credentials, malformed identity, duplicate credential fields, and post-issuance profile/SNS failures. They assert non-null object data, no fabricated or ambiguous PVID, no issued secret in errors, no OTP rotation on pre-issuance denial, and matching log/wire result codes. The existing SQLite-backed freeze test also verifies a wrong token on a frozen account remains ErrCredentials. `go test ./...` and `go vet ./...` passed; the account executable rebuilt successfully.

The rebuilt actual account service was used in the disposable native lab with discovery advertising server 30 while backend configuration admitted only server 1. Tapping Start as Guest returned authenticated code 3 with `ret_data:{}`, no PVID and no OTP. The app displayed its session-expired/sign-in-again screen and Exit button (local displayed Error 2005), without a fabricated account or parser assertion. Repeated with tracker returning code 1 to remove tracker failure as a cause; the screen was unchanged. Private evidence: `.tools/final-errors/run-s57pm2jx`, `run-oy6km1ae`, `register-denial-controlled.png`. This is the failed-registration boundary, not a full gameplay test. Temporary services and test-owned ADB reverse mapping were removed.
