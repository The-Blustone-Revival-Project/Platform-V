<!-- SPDX-License-Identifier: CC-BY-SA-4.0 -->
# {{SERVICE_NAME}} Privacy Policy

**DRAFT — NOT IN FORCE.**

Effective date: {{EFFECTIVE_DATE}} · Version: {{POLICY_VERSION}}

## 1. Who is responsible and what this covers

{{OPERATOR_IDENTITY}}, located in {{OPERATOR_LOCATION}}, is responsible for the
personal-data decisions described here for {{COVERED_SERVICES_AND_DOMAINS}}.
Contact: {{SUPPORT_AND_PRIVACY_CONTACT}}.

This policy applies to the services named above, including the account assistant ({{ASSISTANT_DISPLAY_NAME}}) if provided by
that operator. Other installations of the open-source software and independently
operated game servers have their own operators and policies. A shared project
name or server listing does not establish common control of personal data.

## 2. Information we process and why

**Accounts.** The account platform processes a player account ID, authentication
credentials, chosen nickname, profile-photo reference, account dates and status,
and records needed for account administration. It may record platform-maintained
activity statistics and world-access history, such as days adventuring and worlds
visited. These support sign-in, access control, account displays and self-service.
Account credentials are not intended for public display.

**Discord linking.** If you use Discord sign-in or link a guest account, we
process the Discord account identifier and profile information needed to verify
the link, retrieve an avatar and perform authorized account actions. A Discord
name is not automatically your game nickname. {{DISCORD_SCOPES_AND_PROFILE_FIELDS}}
Discord has its own policy for its services.

**Public profiles.** Your game nickname and copied profile photo can be visible
to other players, including on leaderboards. A Discord avatar is copied when you
link or request a refresh; later changes at Discord do not automatically change
the stored copy. We provide a shared default photo when needed. Discord is an
image source, not a guarantee that an image is appropriate or safe.

Your Discord identifier and login credentials are not public profile fields. If
you use the same nickname or photo elsewhere, people may nevertheless recognize
or connect those profiles. Public photo URLs can be retrieved and cached by
clients or infrastructure independently of account sign-in.

**Support and administration.** We process authenticated requests for export,
deletion, nickname/photo changes, sign-out and account reviews, together with
necessary processing status and administrative records. If you own a game-server
listing, we also process its ownership and management data. Server-owner account
exports include applicable owned-server records.

**Contact form, if enabled.** You can ask for help without signing in. We queue your
reply address and message for email delivery. We use a reference number to
track the request and short-lived fingerprints to limit spam and avoid duplicate
submissions. We remove the queued message after delivery or when the one-year
deadline from submission expires. Designated support volunteers receive a
Discord alert with the reference number only. The alert excludes your email
address and message. Discord may retain delivered alerts separately.

**Support email, if provided.** If you contact us by email, we process your
address, messages, attachments and our replies to handle your request. Mailbox
access and retention are {{SUPPORT_MAILBOX_ACCESS_AND_RETENTION}}. Our automated
PV export does not search the mailbox. Contact the published support address to
request relevant correspondence; we handle these requests manually after
appropriate verification.

**Connections and operational records.** Clients and infrastructure process
network addresses and request metadata to deliver requests, prevent abuse and
diagnose failures. Clients may send device, language, version and environment
fields. Receiving those fields does not mean all are stored. The application's
normal service logs omit account identifiers, credentials and request bodies;
separate proxy, hosting and provider logs must be disclosed here:
{{INFRASTRUCTURE_LOG_FIELDS_AND_PURPOSES}}.

**Optional device statistics.** {{DEVICE_ANALYTICS_ENABLED_AND_SETTINGS}}
If enabled, the platform uses period-specific pseudonyms to count observed device
identifiers and broad categories such as OS family, manufacturer family, language,
screen class and network class. These observations are pseudonymised personal
data, not a guarantee of anonymity. They are not joined to player accounts in the
collector. Only eligible aggregate breakdowns are released after a complete
reporting period; undersized breakdowns are withheld. Raw collection and period
keys follow the retention schedule below. Aggregate reports are not a live player
tracking feed.

## 3. Account-assistant conversations and developer feedback, if provided

We process messages and relevant conversation context needed to respond to you
or carry out an authorized account request. Temporary conversation context,
persistent roleplay transcripts, Discord's messages and provider-held copies are
separate stores; local deletion does not automatically delete the others. The
actual context, providers, retention and enabled transcript handling are:
{{NATARA_MESSAGE_PROCESSING_PROVIDERS_AND_RETENTION}}.

Where transcript logging is enabled, we keep roleplay transcripts so authorized
reviewers can investigate reports of harassment, abuse, other misconduct and
unsafe AI responses.

For an investigation, we may place an evidence hold on a player's records.
This can delay account erasure in Chat and pause routine deletion of whole
scenes involving that player, including messages from other participants.
We limit review to authorized people handling the case. We review holds
and release them when the evidence is no longer needed. The original
retention period still applies, so scenes already past it are eligible for
deletion at the next cleanup.

{{FEEDBACK_COLLECTION_CHOICE_AND_NOTICE}}
Original feedback remains private. The account assistant provides respectfully
reworded summaries with names and directly identifying details omitted, together
with a description of the emotion expressed in the original. These summaries may
be shared with developers and publicly in our Discord group chats. The original
message and its author are not published as part of that process. Rewording and
omitting names do not guarantee that someone cannot recognize a situation or
person from the remaining context.

Submitted feedback is retained until a developer marks it addressed, after which
it is removed from the active feedback store. Backup expiry is described below.
{{FEEDBACK_RAW_ACCESS_CONTROLS_AND_DISPOSAL_VERIFICATION}}
Relevant identities may be needed privately for harassment or abuse
investigations. Access and evidence retention are
{{SENSITIVE_REPORT_ACCESS_AND_RETENTION}}.
An account-management record generated by a chat command is not ordinary chat
history and follows its stated retention period.

## 4. Who receives information

- **Other players and the public:** public nicknames, profile photos, gameplay
  results and any content you post publicly. These can appear in screenshots,
  gameplay videos and promotion of leaderboard results. This does not make private
  Discord identities or original feedback public. Published promotional material
  has this retention/removal process: {{PROMOTIONAL_MATERIAL_RETENTION_AND_REMOVAL}}.
  Deleting an account does not itself remove every published appearance or
  third-party copy; the stated removal process and applicable rights still apply.
- **Selected game servers:** account identity and profile information needed for
  gameplay and credential validation. The selected server receives or processes
  the gameplay credential needed to authenticate you; its operator controls its
  own subsequent gameplay data. Discord identifiers are not included in the
  platform's game-credential validation response.
- **Authorized volunteers and providers:** access appropriate to service operation,
  support and administration. Providers may include hosting/storage/CDN services,
  Discord and an AI service if the account assistant uses one. Identify actual recipients and
  purposes: {{PROVIDERS_ROLES_AND_PROCESSING_LOCATIONS}}.
- **Required disclosures and security:** information necessary to respond to
  applicable legal requirements or address fraud, abuse and threats to safety or
  service security, subject to applicable law.
- **A proposed successor operator:** any intended transfer of personal data will
  be assessed and notified as required by applicable law. Installing the same
  software does not automatically give another operator access to your account
  or data.

We do not sell personal information or use it for targeted advertising. The
current service has no purchases or advertising and does not accept donations.
If those practices change, the policy and any required choices will be updated
before the new processing starts.

## 5. Retention, deletion and backups

The following schedule describes our retention periods and deletion practices,
including the handling of provider-held copies.

| Data | Retention and disposal |
| --- | --- |
| Active account, linked identity, profile and activity data | {{ACCOUNT_RETENTION_AND_DELETION_POLICY}} |
| Replaced profile images and CDN copies | {{PHOTO_AND_CDN_RETENTION}} |
| Submitted feedback | Until marked addressed by a developer; then removed from active storage. {{FEEDBACK_BACKUP_EXPIRY}} |
| Support mailbox correspondence | {{SUPPORT_MAILBOX_ACCESS_AND_RETENTION}} |
| Account requests, exports and processing receipts | {{REQUEST_EXPORT_AND_RECEIPT_RETENTION}} |
| Administrative/audit records and abuse cases | {{AUDIT_AND_ABUSE_RECORD_RETENTION}} |
| Application, transport, proxy, hosting and provider logs | {{LOG_RETENTION_BY_SYSTEM}} |
| Optional device collection and period keys | {{DEVICE_COLLECTION_WINDOW_AND_CLEANUP_PRACTICE}} |
| Released device aggregates | {{AGGREGATE_REPORT_RETENTION}} |
| Service-erasure coordination and Chat erasure receipts | {{SERVICE_ERASURE_COORDINATION_RETENTION}} |
| Transport sessions and cached retry responses | {{TRANSPORT_SESSION_AND_REPLAY_RETENTION}} |
| Backups | {{BACKUP_RETENTION_EXPIRY_AND_RESTORE_DELETION_PROCESS}} |
| Promotional material containing public profiles/results | {{PROMOTIONAL_MATERIAL_RETENTION_AND_REMOVAL}} |

### What happens when you request account deletion

**Access stops immediately.** When you confirm deletion, we freeze your account
and invalidate active game and web sessions and pending export links. We keep
your account data during the waiting period so you can change your mind.
Any game worlds you own become unavailable during this time.

You have **7 days** to cancel under the default settings. If your operator uses a different waiting period, follow the deadline shown when you request deletion.
The deadline runs from the confirmed request, even if you do not receive a
Discord notification.

- **Linked Discord account.** Open `/account` in a private message to the account assistant,
  choose **Cancel deletion** and confirm before the deadline.
- **Guest account.** Request deletion through **My Info** and save the private
  cancellation code before closing the page. Enter it on the account support
  page before the deadline. We store a digital fingerprint of the code to
  verify it. The code works once. Do not share it or clear your game data.
  Cancelling deletion cannot replace lost guest login credentials.

If you cancel, sign in again. Any previous suspension still applies.

**After the deadline**, you can no longer cancel. We begin permanent deletion
of your platform account and send erasure requests to the relevant participating
services. We use your Discord ID for the account assistant and your player ID
for in-game chat and participating game servers. Those services process requests
separately. Their cleanup can take longer, and independent operators may need
to be contacted directly.

We keep some numeric identifiers reserved to prevent reuse. We may retain
stable server IDs after removing identifying details. Audit records,
necessary request receipts and backups follow their separate retention purposes
and schedules. This is not a promise of immediate forensic erasure from every
medium. Copies already obtained by other players, Discord, independent game
servers or a recipient of an export are outside the platform's direct control.

Our arrangements for handling previously deleted accounts when restoring a backup
are described in the backup schedule above. Optional short-lived device
collection and period-key stores must be excluded from backups.

## 6. Your choices and requests

Use {{ACCOUNT_SELF_SERVICE_AND_CONTACT_INSTRUCTIONS}} to request access, export,
correction or deletion of platform-held data, or to ask about its handling. The account assistant
can assist linked Discord users if enabled; available authenticated account pages
can support guest requests. Ownership verification is required. A device ID
alone is not sufficient. {{PRIVACY_CONTACT_ACCESS_IF_DISCORD_UNAVAILABLE}}

The immediate export from My Info covers platform data only. When you
request an export through the account assistant, the platform also asks participating
services for your records. Chat may return feedback you submitted and your
own messages from retained roleplay scenes. We use your Discord account ID
for Chat requests and your player ID for requests to participating game
servers in your recorded visit history.

**Contributions from other services are best effort.** What you receive
depends on whether each service supports exports and acts on our request
before the collection deadline. We can deliver the available data even if
another service does not respond. The combined file shows the status of
each requested contribution. A missing contribution does not mean that
the service holds no data about you.

Support correspondence is handled separately. Use our published support contact
for help with missing records or a broader access request. You can also
contact an independent game server's operator directly.

Where enabled, we sign exports. The signature helps verify the issuer and detect
changes to the file. It cannot establish that every record was included
or guarantee that another service will import your data.

Depending on applicable law and the processing involved, you may have additional
rights to object, restrict processing, withdraw consent, request portability or
complain to a relevant authority. {{APPLICABLE_PRIVACY_RIGHTS_AND_REQUEST_TIMING}}
Where consent is the basis, withdrawal does not retrospectively invalidate prior
lawful processing. Terms acceptance alone is not consent to optional processing.

## 7. Locations, safeguards and younger players

Volunteers, hosts and providers may be in different countries. Actual processing
locations and any required transfer arrangements are
{{PROCESSING_LOCATIONS_AND_APPLICABLE_TRANSFER_ARRANGEMENTS}}.
{{PROCESSING_PURPOSES_AND_APPLICABLE_LEGAL_BASES}}

We use access controls and safeguards appropriate to the service, but cannot
guarantee that data will never be lost, exposed or made unavailable. Account
credentials and sensitive export files should not be posted publicly.

The service is intended for players aged at least 13 who also meet applicable
higher local requirements. Discord-linked features have Discord's separate
eligibility requirements. Contact us about suspected collection from an
ineligible child so we can assess and address it. {{CHILD_DATA_RESPONSE_PROCESS}}

## 8. Updates and contact

We publish the current version and effective date on this policy page. Our normal
announcement process is {{POLICY_CHANGE_NOTICE_PROCESS}}; an individual message
to every player is not promised. Additional notices or choices required by law
still apply. Contact {{SUPPORT_AND_PRIVACY_CONTACT}} with questions or requests.

---

Adapted from Automattic's [Privacy Policy](https://github.com/Automattic/legalmattic/blob/79db26dbedd0d7fc61f55b0f730f9f06898fbc65/Privacy-Policy.md).
Modified for volunteer-operated online services by Blustone Revival contributors.
This document is licensed under [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/);
see [LICENSE.txt](LICENSE.txt). Automattic does not endorse this adaptation.
