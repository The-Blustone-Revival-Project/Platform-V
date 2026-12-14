# Player self-service planning

Recorded 2026-12-13. This document preserves planning context. The implementation and current API/configuration are described in [Player services](player-services.md), which takes precedence over older pending/proposed statements below. Real Discord/provider acceptance and the native My Info linking UI remain outstanding.

## Confirmed direction

- A player with a linked Discord identity can request credential revocation/sign-out-all, account deletion and account data export through Natara. PV resolves the linked PVID rather than trusting an arbitrary PVID supplied as proof of ownership.
- Account creation can start in Discord using Discord OAuth. Completing it creates an already-linked PV account; creating a guest in the game first is not required.
- Facebook and Twitter login will not be supported.
- A PV Owner may freeze an account immediately, optionally specifying a resume date/time. An absent resume means indefinite freeze. The implemented policy preserves vs_token and invalidates OTP; see the current player-services guide.
- Export and deletion operate on PV-controlled data only. Independent game services are not contacted by this iteration.
- No email subsystem is included. Partner privacy integration is deferred to a future authenticated API.

## PV-managed Discord profile photos

Confirmed: PV owns the player's in-game profile picture and stores a copy of their Discord photo. Natara can request an updated copy when the player asks. A Discord avatar change alone must not silently replace the game's stored photo. The feature and Natara refresh endpoint are implemented; account responses supply the PV-hosted URL when a copy exists.

Recorded design choices (current defaults are in [Player services](player-services.md)):

- Copy the global Discord avatar at Discord account creation/linking. Later refreshes are explicit player requests through Natara over the internal authenticated API. PV resolves the actor's linked PVID and limits the operation to that account; a caller-supplied PVID or arbitrary image URL is not ownership proof.
- Natara supplies fresh Discord avatar metadata for the authenticated actor. PV constructs the permitted Discord CDN URL, downloads with strict size/time limits, validates and re-encodes a static PNG, and atomically publishes it. Animated avatars use a static image. Use a local default when no custom avatar exists; native image constraints need verification. There will be no PV photo-upload website: players change their photo in Discord and ask Natara to refresh it.
- Initially store image files in a persistent Docker volume, with ownership/source/version metadata in SQLite. No Azure storage account or CDN is required. Keep an image-storage interface so object storage can be added later.
- Return a PV-hosted HTTPS image URL in `profile_url`. Use a new opaque filename and URL after every photo update so cached clients can fetch the replacement without exposing the Discord account ID in the URL. Client cache accumulation is an accepted working assumption, not a measured eviction policy. Native cache refresh timing and propagation into game-owned profile records still require validation; changing PV storage does not instantly update an already displayed game profile.
- Preserve the prior photo if fetching/conversion fails. Support idempotent refresh requests and prevent an older concurrent refresh from overwriting a newer one. Do not log credentials or image payloads.
- Delete PV-controlled photo files and metadata with account deletion; include applicable profile metadata/photo in PV data export. Old versions require bounded retention/cleanup, and optional infrastructure caches need an explicit purge/expiry policy.

Discord documents avatar CDN image formats in its [image reference](https://docs.discord.com/developers/reference#image-formatting). The implemented API contract and current image-processing defaults are documented in [Player services](player-services.md); the bullets above preserve design context.

## Confirmed freeze policy

Block account/game authentication while frozen and invalidate the current OTP. Reaching the resume date or a PV Owner unfreezing the account permits a fresh login; it must not revive the old OTP. Keep authenticated Discord self-service available for export/deletion/sign-out requests while frozen. Preserve `vs_token` during freeze. After resumption, the existing credential may authenticate again and obtain a new OTP; the old OTP remains invalid. This policy is approved and implemented.

## Partner API deferred

The previous partner-email design was withdrawn before publication. This service has no email sender, provider configuration, email templates or partner-dispatch queue. All export paths return PV-held data only. Deletion likewise performs PV-owned account/profile/owned-server cleanup; game servers hold independent data. Future cross-server export/deletion coordination requires an authenticated API, with a contract and authorization policy still to be designed. No partner cooperation is claimed by current request progress.

Server records retain stable IDs when Disabled and retain ownership history for PV administration. No partner email address is collected or required. Guest ownership can be established by the authenticated My Info flow; exported PV data can be downloaded with a private, short-lived browser handoff. Lost credentials remain a support/ownership-verification issue; a device ID alone is not proof.

## Recovered client OAuth evidence

Read-only reconstructed source references:

- `D:/code/src/game/PVSNSList.hpp`: discovery `sns_list` is an ordered provider-number list filtered to 0, 2, 4, 5, 6, 7.
- `D:/code/src/game/PVSNSStates.hpp`: local native SDK support flags are separate; initialization enables 2, 6 and 7.
- `D:/code/src/game/PVSNSLogin.cpp` and `PVSNSProviderLogin.cpp`: native Facebook/Twitter selections call fixed Java commands `FacebookSignIn` and `TwitterSignIn`. A discovery-list change alone does not convert those SDKs to Discord.
- `D:/code/src/game/PVAccountLoginByMail.cpp`: provider 0 opens a configurable `email_login` web URL and does not require an existing guest PVID.
- `D:/code/src/game/PVAccountOpenWebLogin.cpp` and `PVAccountWebSelectSNS.cpp`: the web callback can feed account identity/credential fields into the ordinary account-login request when the chosen provider is not locally SDK-supported.

The strongest candidate to test is a Discord-hosted sign-in page through the existing generic web-login path, with discovery advertising the appropriate existing entry and PV owning OAuth verification and secure handoff. Do not assign an arbitrary new provider number or treat a claimed Discord ID as authentication. A [BlueStacks simulation](web-login-simulation.md) verified the existing Email Sign In WebView, redirect, credential callback and subsequent encrypted account login without additional APK changes. Server-side Discord authorization, secure browser handoff and guest linking are implemented and tested with a simulated provider. Real Discord and native My Info acceptance remain outstanding; see [web hosting](web-hosting.md) and [validation](validation.md). The native selector still says Email Sign In; relabeling is a separate UI/resource task.

References: [Discord OAuth2 documentation](https://docs.discord.com/developers/topics/oauth2).
