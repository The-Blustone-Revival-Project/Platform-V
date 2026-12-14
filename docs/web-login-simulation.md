# Client web-login simulation — 2026-12-13

## Result

The isolated Android client completed a simulated hosted authorization flow through its existing Email Sign In entry and submitted the returned credentials to `/v2/account/Login`. The local PV account backend accepted those exact credentials with result code 1; transport returned an authenticated encrypted response. This confirms the tested client-side web-to-account-login handoff, not a completed Discord integration.

## Setup and observations

Used only the separate BlueStacks package `com.vshower.prd_sr.pvaccountlab` on `127.0.0.1:5555`. The original app, recovered accounts, original binary/source and independent emulator `emulator-5588` were not changed. The disposable package data was cleared to start with no PVID. Existing instrumented APK and account/transport executables were reused without further APK changes. All fixture services listened on host loopback; no Discord account or production services were used.

1. Discovery advertised `sns_list: [0]` and an `email_login` URL record with format `?app_code=%s&market=%d&lang=%s`.
2. The native Sign In selector displayed **Email Sign In**. Selecting it opened the configured URL in the original embedded WebView, with `_SR`, market 1 and language `en`.
3. The local page offered an explicit synthetic authorization action. It followed a 302 redirect to a local callback URL containing a dummy code/state. No OAuth token exchange or state validation was claimed by this deliberately minimal fixture.
4. The callback returned a newly generated local account's credentials through `VSWebViewBridge.SetData(...)`, followed by `VSWebViewBridge.CloseView()`.
5. The original client submitted `/v2/account/Login` through real shared-key transport. A private logical-backend observer compared the incoming PVID and `vs_token` with the in-memory fixture identity and recorded only equality, not credentials. Both matched; request `sns_type` was 0. The actual local account backend returned code 1, and the gateway recorded an authenticated response.
6. The WebView closed and native startup continued into data loading. Gameplay acceptance was outside this test; unrelated game/tracker paths used fixture failures.

The fixture account was provisioned using the existing local guest backend solely as a credential source. This does not implement Discord account creation/linking or make the synthetic account a real Discord identity. Fresh-client success shows that a guest account need not first be created by the game UI.

## Cancellation check

After clearing only the disposable lab package again, reopened Email Sign In and closed the WebView using its native X before authorization. The client returned to the title screen. The event log contained no additional account login or authorization callback. Screenshots `cancel-before.png` and `cancel-after.png` preserve this case.

## Callback shape tested

```json
{
  "result_code": 1,
  "action_type": 1,
  "ret_data": {
    "sns_type": 0,
    "pvid": 123456789,
    "email": "simulation@example.invalid",
    "vs_token": "<synthetic credential supplied privately>",
    "sns_id": "local-discord-fixture",
    "sns_email": "simulation@example.invalid"
  }
}
```

The PVID above is illustrative; the actual test used a randomly allocated local PVID. Provider 0 selects the existing web-login mechanism. It does not mean the production service should trust a client-supplied Discord identity or invent an unsupported native provider number.

## Remaining real Discord integration work

- Register the Discord OAuth application and HTTPS callback, perform server-side authorization-code exchange and identity verification, and bind the result to a protected, expiring login attempt.
- Test Discord's actual authorization UI, cookies, redirects, MFA and any embedded-browser restrictions on supported devices. This loopback HTTP simulation did not test Discord's site or production HTTPS compatibility.
- Implement account creation/linking and secure delivery of the resulting PV credentials. Discord access/refresh tokens must stay out of the native callback and logs.
- The existing native selector still says **Email Sign In**. Changing that label to Discord is a separate resource/UI task.
- Existing-account switching, conflicting identities, account freezes and real failure/retry behavior require their own acceptance cases.

## Private evidence

Excluded from Git: `.tools/web-login/web_lab.py`, `run-6sbifc4_/events.jsonl`, `sign-in2.png`, `web-open.png`, `callback.png`, and `returned.png`. The event log records route/status and identity-match booleans, without credential values. Runtime databases, keys, APKs and the callback's in-memory synthetic credentials are private lab artifacts.

The lab app was stopped and all temporary fixture processes and the test-owned ADB reverse mappings were removed after testing.

## Providers 4 and 5 through the hosted login — 2026-12-14

Repeated the synthetic authorization experiment in the same disposable BlueStacks package, with existing instrumented APK and loopback-only account/shared-key/transport lab. No APK/source patches or production provider configuration were changed. Only the disposable package was cleared between cases. The original app and recovered accounts were not used. No real Discord, Facebook or other external authorization was performed.

| Discovery sns_list | Web callback sns_type | Native result |
| --- | --- | --- |
| [5] | 5 | One Email Sign In entry opened configured email_login; callback credentials reached account Login with sns_type 5 and were accepted. |
| [4] | 4 | Same hosted entry; Login carried sns_type 4 and the exact synthetic PVID/vs_token. Authenticated success. |
| [0,4,5] | 5 | Still only one Email Sign In button, not three provider buttons. Hosted callback again reached Login as type 5. |
| [0] | 5 | Advertised-only-0 control also accepted callback type 5 and forwarded the exact synthetic credentials successfully. |

Every accepted case used `VSWebViewBridge.SetData`/`CloseView` and recorded a matching-identity boolean at the logical backend, plus an authenticated protected Login response. The native selector screenshots show the same Email Sign In text for the individual and combined provider lists. The test demonstrates client web-handoff compatibility for non-SDK callback IDs 4 and 5, independently of whether the exact callback ID was advertised. It does not demonstrate extra native buttons, separate provider-specific URL keys, arbitrary out-of-range IDs, provider account binding/unbinding/My Info presentation, persistence of those provider selections across later app launches, or real Discord OAuth compatibility. Game loading after account success is not gameplay acceptance.

This matches the recovered `PVAccountWebSelectSNS.cpp` branch: supported native types request SDK login; a non-SDK type consumes the web-returned account credential fields and performs ordinary PV Login. The tested website can offer several OAuth choices itself, without embedding each SDK. Additional native branded choices do not follow automatically from adding 4/5 to discovery.

Private evidence: `.tools/sns-provider/sns_lab.py`, `run-oq02wzw0/events.jsonl` (5), `run-8upcl7p5/events.jsonl` (4, combined, advertised-0 control), `provider5-selector.png`, `provider4-selector.png`, `combined-selector.png`, `provider5-after-login.png`. Logs contain provider IDs and equality/presence booleans, not PVID/vs_token values. Temporary services and the test-owned reverse mapping were removed afterward. Production discovery remains provider 0 and its Discord callback remains type 0.

## SDK-provider selector visibility — 2026-12-14

A fresh disposable client received discovery sns_list [0,2,6,7]. Opening Sign In displayed four distinct choices: Facebook Sign In (2), Twitter Sign In (6), Google Sign In (7), and Email Sign In (0), followed by Cancel. No provider button was selected and no account/provider login was attempted. Thus the selector can display SDK-provider buttons, while the prior [0,4,5] case displayed only one Email entry. Google button visibility alone does not establish successful Google SDK authentication.

Private evidence: `.tools/sns-provider/run-9l91h6pt/events.jsonl` records the exact advertised list; `.tools/sns-provider/native-provider-selector.png` shows the selector. Original/recovered app data was untouched. The temporary fixture and its ADB reverse mapping were removed after this display-only check. Production remains configured for web provider 0.
