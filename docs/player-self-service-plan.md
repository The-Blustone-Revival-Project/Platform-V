# Player self-service planning

Recorded 2026-12-13. This document preserves planning context. The implementation and current API/configuration are described in [Player services](player-services.md), which takes precedence over older pending/proposed statements below. Real Discord/provider acceptance and the native My Info linking UI remain outstanding.

## Confirmed direction

- A player with a linked Discord identity can request credential revocation/sign-out-all, account deletion and account data export through Natara. PV resolves the linked PVID rather than trusting an arbitrary PVID supplied as proof of ownership.
- Account creation can start in Discord using Discord OAuth. Completing it creates an already-linked PV account; creating a guest in the game first is not required.
- Facebook and Twitter login will not be supported.
- A PV Owner may freeze an account immediately, optionally specifying a resume date/time. An absent resume means indefinite freeze. The implemented policy preserves vs_token and invalidates OTP; see the current player-services guide.
- Deletion/export completion is guaranteed only for PV-controlled data. Requests to independent game services are best effort and must have separate recorded outcomes, not an overall claim that every server completed them.
- Server owners need a request-handling email when automation is unavailable, including the current period before automation is implemented. Mail capability is therefore needed; the optional SMTP sender and request coordinator are implemented.

## PV-managed Discord profile photos

Confirmed: PV owns the player's in-game profile picture and stores a copy of their Discord photo. Natara can request an updated copy when the player asks. A Discord avatar change alone must not silently replace the game's stored photo. The feature and Natara refresh endpoint are implemented; account responses supply the PV-hosted URL when a copy exists.

Proposed implementation defaults:

- Copy the global Discord avatar at Discord account creation/linking. Later refreshes are explicit player requests through Natara over the internal authenticated API. PV resolves the actor's linked PVID and limits the operation to that account; a caller-supplied PVID or arbitrary image URL is not ownership proof.
- Natara supplies fresh Discord avatar metadata for the authenticated actor. PV constructs the permitted Discord CDN URL, downloads with strict size/time limits, validates and re-encodes a static PNG, and atomically publishes it. Animated avatars use a static image. Use a local default when no custom avatar exists; native image constraints need verification. There will be no PV photo-upload website: players change their photo in Discord and ask Natara to refresh it.
- Initially store image files in a persistent Docker volume, with ownership/source/version metadata in SQLite. No Azure storage account or CDN is required. Keep an image-storage interface so object storage can be added later.
- Return a PV-hosted HTTPS image URL in `profile_url`. Use a new opaque filename and URL after every photo update so cached clients can fetch the replacement without exposing the Discord account ID in the URL. Client cache accumulation is an accepted working assumption, not a measured eviction policy. Native cache refresh timing and propagation into game-owned profile records still require validation; changing PV storage does not instantly update an already displayed game profile.
- Preserve the prior photo if fetching/conversion fails. Support idempotent refresh requests and prevent an older concurrent refresh from overwriting a newer one. Do not log credentials or image payloads.
- Delete PV-controlled photo files and metadata with account deletion; include applicable profile metadata/photo in PV data export. Old versions require bounded retention/cleanup, and optional infrastructure caches need an explicit purge/expiry policy.

Discord documents avatar CDN image formats in its [image reference](https://docs.discord.com/developers/reference#image-formatting). These storage and refresh details are proposals supporting the confirmed requirement, not an implemented API contract.

## Confirmed freeze policy

Block account/game authentication while frozen and invalidate the current OTP. Reaching the resume date or a PV Owner unfreezing the account permits a fresh login; it must not revive the old OTP. Keep authenticated Discord self-service available for export/deletion/sign-out requests while frozen. Preserve `vs_token` during freeze. After resumption, the existing credential may authenticate again and obtain a new OTP; the old OTP remains invalid. This policy is approved and implemented.

## Proposed minimal mail boundary, pending approval

Use one operator-configured outbound SMTP submission relay. Support implicit TLS (usually port 465) and mandatory STARTTLS (usually 587), certificate verification, username/password secrets and an explicitly configured trusted relay without authentication if required. Never silently downgrade to plaintext. Sender address and Reply-To are platform settings. Do not implement an SMTP server, inbox polling, IMAP/POP, marketing mail or vendor-specific sending adapters initially.

Use a SQLite outbox with bounded retries and stable request/Message-ID correlation. Distinguish submission to the relay from confirmed delivery or completed external deletion/export. Manual replies go to the configured support mailbox; no automatic interpretation of inbound email is assumed.

Require a verified owner request-handling address, private to that owner/PV administration. Start with contact verification and external deletion/export request templates. Send only request correlation, affected PVID/server and return instructions—never `vs_token`, OTP, Discord OAuth tokens or export archives as attachments. Provide export downloads through an authenticated, expiring retrieval mechanism instead.

Track PV completion independently of each external server: requested, pending/failed, submitted, owner-reported completion or unconfirmed. Player-facing external progress must be method-neutral: report "Submitted", without exposing whether submission used email or an automated service. Submission does not establish completion. Automated third-party completion and inbound email processing remain future work. Exact retry/retention settings and mail credential/provider compatibility will be chosen before implementation.

## Server access history and retained server records

PV must retain a per-account record of servers potentially accessed. The existing client supplies `srv_id` to guest registration and account login (`internal/httpapi/http.go`); successful account operations can therefore record the PVID, stable server ID, and first/last authorized selection without changing the client. This establishes possible access, not proof that gameplay began. Access-history persistence now commits alongside successful guest registration and account login.

Track history coverage explicitly. An account tracked continuously from creation with no selections is different from an account with unknown history. For unknown periods, conservatively include every server whose available lifetime overlaps the account's untracked lifetime, including servers registered after account creation and subsequently disabled. A successful login history alone is not complete if the client can switch servers without another observed account operation; that path still needs verification or game-side reporting.

Prefer the name **Disabled** for retained server records. The implementation now exposes Disabled with a reversible operation and retains legacy tombstones. Preserve stable IDs, lifecycle dates, ownership and request-handling contact history needed to coordinate external data requests. Disabled servers should disappear from discovery and reject new entry while remaining available to request coordination.

## Guest privacy-request handling

Discord linking provides the planned automated self-service interface; it must not be described as a prerequisite for privacy rights. A guest account identified only by a persistent PVID or device identifier may still involve personal data. Treat stored identifiers conservatively and do not use a device ID alone as proof of account ownership.

For implementation, retain per-PVID server selections from guest registration/login onward, before Discord linking, and preserve that history when the same account is linked. A linked player's current/frequented server is useful but does not establish that no other server holds their data. Unknown historical coverage still requires the conservative fallback above.

Provide a support request path for unlinked guests and assess proportionate ownership proof, potentially a secure authenticated account-control flow. Do not request passwords or `vs_token` through ordinary email/Discord messages. The lost-credential case may be unverifiable; do not invent certainty or collect extra identity data solely to identify an otherwise unidentifiable player.

EU GDPR Article 11 addresses processing that does not require identifying a person and permits additional information supplied by the person to enable identification. Article 12(2)/(6) addresses facilitating rights and proportionate verification. This planning note is not a determination that the restoration complies with all applicable law; access, erasure and portability have different conditions/exceptions.

References: [GDPR Article 11, adopted text](https://www.legislation.gov.uk/eur/2016/679/article/11/adopted/data.htm), [Article 12, adopted text](https://www.legislation.gov.uk/eur/2016/679/article/12/adopted/data.htm), [Recital 30 and Article 4, EU text](https://eur-lex.europa.eu/legal-content/EN/TXT/PDF/?uri=CELEX:32016R0679).

## Operator choice of email provider

Confirmed: operators may choose either an email-sending service or an existing personal Gmail account. Neither Microsoft Exchange nor a paid business-mail subscription is required. Both options use the same configurable SMTP sender; mail sending is implemented, and concrete settings are documented in player-services.md.

### Email-sending service

An operator can use an SMTP-capable transactional email service, such as SMTP2GO or Brevo, or an existing mail provider that permits application sending. Obtain SMTP credentials from that provider, complete its sender/domain verification, and configure its SMTP host, port, TLS mode, username, secret and permitted From address. Use port 587 with mandatory STARTTLS where supported. Plan allowances and sending policies depend on the provider; selecting a specific vendor is not a PV requirement.

### Personal Gmail account

A free personal Gmail account can supply the sender identity for a small installation:

| Setting | Value |
| --- | --- |
| SMTP host | `smtp.gmail.com` |
| Port | `587` |
| TLS mode | Mandatory STARTTLS, with certificate verification |
| Username | Full Gmail address, such as `your-account@gmail.com` |
| SMTP secret | A Google App Password, not the normal account password |
| From address | The same Gmail address for the simplest setup |

Enable Google 2-Step Verification, then create an App Password in the Google account settings. App Passwords can be unavailable for accounts using Advanced Protection, security-key-only 2-Step Verification or organization restrictions. Google recommends OAuth when available; OAuth mail authorization is outside the initial username/App-Password SMTP configuration. Google revokes App Passwords when the account password changes, requiring the configured secret to be replaced.

Google currently documents a personal-account limit of up to 500 messages per day, with additional recipient and anti-abuse restrictions; this is a ceiling, not a guaranteed sending allowance. It is suitable for low-volume operational messages rather than bulk mail. Gmail delivers to external recipients, including Outlook addresses. Store the App Password as a deployment secret and never include it in source control, logs or Natara responses. Replies can arrive in the Gmail mailbox; PV does not need inbox access.

### Running on Azure

Azure's outbound port 25 restrictions do not block authenticated submission to an email provider on port 587. PV submits to the configured provider, which handles onward delivery; it does not deliver directly to recipients' mail servers. Operator firewall/network rules must also permit outbound submission.

References: [SMTP2GO setup](https://support.smtp2go.com/hc/en-gb/articles/12747932085145-Quick-Start-Guide), [Brevo](https://www.brevo.com/), [Google App Passwords](https://support.google.com/accounts/answer/185833), [Gmail SMTP settings and limits](https://developers.google.com/workspace/gmail/imap/imap-smtp), [Gmail sending limits](https://support.google.com/mail/answer/22839), [Azure SMTP network restrictions](https://learn.microsoft.com/en-us/troubleshoot/azure/virtual-network/troubleshoot-outbound-smtp-connectivity).

## Azure SMTP compatibility

The proposed generic SMTP sender can support Azure Communication Services Email through `smtp.azurecomm.net`, port 587 with mandatory STARTTLS, an Azure SMTP username, an Entra application client secret, and a verified sender/domain. No Azure-specific sending SDK is necessary. PLAIN and LOGIN authentication are implemented over verified TLS; real Azure integration is not yet tested.

Microsoft currently lists ACS Email for retirement on September 30, 2028, with onboarding/expansion restrictions beginning October 23, 2026. Keep the SMTP provider configurable rather than coupling account workflows to Azure.

References: [Azure SMTP setup](https://learn.microsoft.com/en-us/azure/communication-services/quickstarts/email/send-email-smtp/send-email-smtp), [Azure SMTP authentication](https://learn.microsoft.com/en-us/azure/communication-services/quickstarts/email/send-email-smtp/smtp-authentication), [ACS retirement guide](https://learn.microsoft.com/en-us/azure/communication-services/acs-retirement-and-breaking-changes-guide).

## Recovered client OAuth evidence

Read-only reconstructed source references:

- `D:/code/src/game/PVSNSList.hpp`: discovery `sns_list` is an ordered provider-number list filtered to 0, 2, 4, 5, 6, 7.
- `D:/code/src/game/PVSNSStates.hpp`: local native SDK support flags are separate; initialization enables 2, 6 and 7.
- `D:/code/src/game/PVSNSLogin.cpp` and `PVSNSProviderLogin.cpp`: native Facebook/Twitter selections call fixed Java commands `FacebookSignIn` and `TwitterSignIn`. A discovery-list change alone does not convert those SDKs to Discord.
- `D:/code/src/game/PVAccountLoginByMail.cpp`: provider 0 opens a configurable `email_login` web URL and does not require an existing guest PVID.
- `D:/code/src/game/PVAccountOpenWebLogin.cpp` and `PVAccountWebSelectSNS.cpp`: the web callback can feed account identity/credential fields into the ordinary account-login request when the chosen provider is not locally SDK-supported.

The strongest candidate to test is a Discord-hosted sign-in page through the existing generic web-login path, with discovery advertising the appropriate existing entry and PV owning OAuth verification and secure handoff. Do not assign an arbitrary new provider number or treat a claimed Discord ID as authentication. A [BlueStacks simulation](web-login-simulation.md) verified the existing Email Sign In WebView, redirect, credential callback and subsequent encrypted account login without additional APK changes. Real Discord authorization, production HTTPS/browser compatibility, secure credential handoff and account linking remain to be implemented and tested. The native selector still says Email Sign In; relabeling is a separate UI/resource task.

References: [Discord OAuth2 documentation](https://docs.discord.com/developers/topics/oauth2), [TLS for SMTP submission](https://www.rfc-editor.org/rfc/rfc8314).
