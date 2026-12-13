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
