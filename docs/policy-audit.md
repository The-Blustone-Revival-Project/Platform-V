# Player privacy and control audit

Status: review findings, not a compliance opinion or an approved change in policy. This audit examines implementation and configuration, not player records. No services, permissions or deployed retention settings were changed.

## Conclusion

The proposed policies are not ready to publish. Several protections describe the intended service rather than its current behavior. The most serious gaps concern Chat: conversation retention, attribution of feedback, deletion of addressed feedback, and coverage of privacy requests. These are implementation gaps, not reasons to weaken the promises silently.

## Scope and evidence

Reviewed Platform-V, Transport, Chat/Natara, Service Health, Maintenance, production backup procedures, and selected running configuration. Local source versions: Platform-V 4ae4677 plus existing uncommitted policy work; Transport 74bbb97; Chat 729d16c; Service Health 5398f8f; Maintenance f65169e. The deployed Chat image reports cee38f996471b8ee400dbed70909616d40f6db29; relevant feedback and logging behavior was separately checked in deployed source. A source finding is not proof that a particular player's data was collected.

Private runtime evidence and infrastructure findings are kept in the deployment repository's `reviews/policies/` directory. This report contains no credentials, player records, private message samples or administrator identifiers.

## Publication blockers

| Priority | Finding | Player impact and required resolution |
| --- | --- | --- |
| High | Chat explicitly permits crediting feedback by stored display name. The model receives the original text and display name. | Conflicts with names being withheld. Remove that instruction, minimize identifying input and add enforceable safeguards; a request to the model to reword is not a guarantee of anonymity. |
| High | Closing feedback updates its state; it does not erase the original text or name. | Conflicts with deletion when addressed. Define and implement active deletion, including copies in current processing state and backup expiry. |
| High | Chat persists roleplay prompts, model requests and replies, including identifying metadata. | The intended feedback-only retention statement is false for the wider Chat service. Production scene retention is 30 days measured from the newest transcript write, so older messages in an active scene can remain longer. Distinguish roleplay transcripts from Natara's bounded in-memory conversation context. Decide whether to stop persistent logging or disclose and justify it, with player controls. |
| High | Directed messages and mentions are automatically classified as feedback, including questions. | Intentional feedback submission is not reliably distinguished from ordinary conversation. Provide an explicit submission action or a clearly explained choice before collection. |
| High | PV account export/deletion does not coordinate deletion or export of Chat transcripts, feedback or assistant state. | A player can delete their account while bot-held personal data remains. Add a coordinated workflow or a usable separate request process. Feedback indexed only by display name also makes reliable ownership matching difficult. |
| High | Backup restore has no documented durable reconciliation of deletions completed after the snapshot. | A restore can revive deleted accounts, credentials or other records. Keep a minimal deletion record outside the restored snapshot and apply it before reopening, with a tested procedure and bounded retention. |

Relevant source: `player_feedback.py`, Chat `discord_service.py` (`feedback_instructions`, directed-message classification and scene creation), `scene_logging.py`, `scene_service.py`, and `remembered_facts.py`; PV [player service](../internal/player/service.go). Chat source paths above are relative to its repository root.

## Other retention and access findings

- **PV registry audit records — source remediation implemented, not deployed:** automatic expiry now defaults to 365 days, configurable with `REGISTRY_AUDIT_RETENTION`, with startup/hourly cleanup. Records survive account deletion until expiry. Production remains as observed in the original audit until this change is deployed.
- **Assistant operation receipts:** Chat `pv_commands.py` stores actor, method, path, request body, revision and outcome. It removes records older than seven days only when preparing another operation. This is not guaranteed seven-day deletion; idle installations retain older rows. It does not store the full backend response in this table. PV registry receipts have similar opportunistic cleanup; do not confuse these with regularly cleaned player receipts.
- **Remembered facts:** authorized administrators can persist facts indefinitely. This is not automatic player profiling, but personal information entered there has no identified player self-service removal/export path. Establish a rule against unnecessary personal facts and a correction/deletion mechanism.
- **Device aggregates:** released reports have no storage expiry found. Returning only the latest 240 reports is an API limit, not deletion. Choose a retention period. Monthly minimum-count suppression and period-specific pseudonyms are useful protections, not a proof of irreversible anonymity. No individual collection opt-out was identified; enabling collection is currently an operator decision.
- **Operational logs:** production Loki retains seven days; container logs rotate by size, not age. Front Door and audited Blob access diagnostic settings are absent. The maintenance Function separately has Application Insights request retention of 90 days, confirmed at the AppRequests table despite its workspace default of 30 days. Request telemetry fields were not sampled: do not claim that request bodies are logged, or that every infrastructure log is covered by Loki's seven-day period.
- **Backups:** encrypted snapshots expire under a 30-day lifecycle. Raw device collection and its keys are excluded. Chat SQLite state, including feedback and operation receipts, is included; scene transcript folders are not copied by that backup script. Closed feedback remains in fresh snapshots while it remains in the live database. Lifecycle deletion is asynchronous.
- **Photos:** the origin cleans unreferenced photos periodically, not instantaneously; public caching and copies obtained by players are separate. Shared default images are preserved. Audited profile storage has no blob soft-delete, versioning or container soft-delete enabled. This does not erase external caches on demand.
- **Exports:** PV-only export is accurately described. Bot-delivered export messages have a default 24-hour deletion scheduler with retry on Discord errors. PV request records default to 30 days and receipts to seven days; incomplete deletion work remains pending. Removing a message is not a promise to erase every Discord-held copy.

## Policies that deserve reconsideration

These are recommendations for operator decisions, not newly adopted rules.

1. **Broad account deletion without notice:** distinguish emergencies, misconduct and unavoidable disasters from discretionary routine deletion. Give a reason, an appeal path and an export opportunity where practical. Volunteer operation and lack of an uptime guarantee do not require arbitrary treatment.
2. **Discord as the only private contact:** account loss, suspension or inability to use Discord must not make a privacy request impossible. Public GitHub issues are not a private channel for credentials or exports. Choose a workable fallback; it need not be email.
3. **Indefinite promotion:** the approved approach permits public nicknames/photos and rankings to remain in promotional material indefinitely. Explain this clearly and provide a practical request process for first-party removal or obscuring, without promising control over third-party copies. Consider a promotion preference, especially for younger players.
4. **Public feedback summaries:** names removed does not mean a distinctive complaint cannot identify its author. Emotional labels can also misrepresent someone. Let players choose private feedback and correct a misleading summary; avoid publicizing sensitive personal situations.
5. **Analytics control:** consider a player opt-out or disable collection until its purpose, reporting value and retention are settled. A small audience is a reason to suppress reporting, not lower protections without explanation.
6. **Administrative access:** technical access by VM/database operators remains possible. Do not describe raw feedback as inaccessible to all volunteers. Specify authorized roles and require an operational reason to inspect it.

## Unknowns still requiring decisions or verification

| Unknown | What is needed |
| --- | --- |
| Private contact and fallback | Exact private Discord instructions plus an alternative when Discord or the linked account is unavailable. |
| Operator jurisdiction and applicable rights | Confirm operator location, applicable obligations, request timing and grounds for processing. Software cannot decide these facts. |
| Children | A practical report, assessment and removal/restriction process; Discord membership does not prove age. |
| AI processing | Confirm the OpenAI organization/project's actual retention controls, processing region and contractual settings. `store:false` does not establish Zero Data Retention. |
| Provider and volunteer access | Who can access content, from where, and which arrangements apply. Provider location is not necessarily the VM's region. |
| Retention choices | Set audit/abuse, aggregate and assistant-state periods, and whether transcripts should exist at all. |
| Deletion after restore | A working reconciliation design and an isolated restore verification. |
| Policy acceptance and notices | Confirm what the native client actually presents and records. A discovery link alone is not evidence of acceptance or consent. |
| Correction and appeal procedure | Decide who handles requests, how private verification works, and how conflicts or unavailable volunteers are handled. |

## Controls already worth keeping

PV and Transport use restricted operational logging rather than dumping request bodies or credentials. Guest users have authenticated account-page export/deletion rather than needing to prove ownership with a device ID. Nickname uniqueness, preservation of the shared default photo, scoped internal authorization, short-lived browser/download credentials, aggregate suppression and exclusion of raw analytics from custom backups are useful safeguards. The public health report does not need player-level analytics, and browser connectivity checks need not become a tracking feed.

## Provider references

OpenAI documents standard API abuse-monitoring retention of up to 30 days, subject to exceptions and approved alternative controls; API storage flags alone do not prove those alternatives are enabled. [OpenAI data controls](https://developers.openai.com/api/docs/guides/your-data).

Discord retains information under its own rules; operator deletion of a bot message is not a guarantee of immediate deletion of every provider-held copy. [Discord retention](https://support.discord.com/hc/en-us/articles/5431812448791-How-long-Discord-keeps-your-information).

A useful backup-deletion design reference is keeping erased information beyond use until backup expiry and preventing its return to active use. Applicability depends on the operator's obligations. [ICO erasure guidance](https://ico.org.uk/for-organisations/uk-gdpr-guidance-and-resources/individual-rights/individual-rights/right-to-erasure/).

## Recommended order

First resolve feedback attribution, collection and deletion; then choose transcript handling and coordinate Chat privacy requests. Establish deletion reconciliation before relying on disaster restores. Set remaining retention periods and a private request channel. Only then finalize and publish the policies. Signed-export redesign remains a separate, already recorded task.

## Follow-up: support mailbox

The operator has supplied support@vshower.com as a private fallback to Discord,
with two authorized volunteers, and chosen one-year message-age deletion across
folders regardless of case status. See [the manual procedure](support-mailbox.md).
Mailbox configuration and recoverable-copy behavior await operator confirmation.
Policy drafts and Natara implementation guidance now distinguish PV application
exports from manual correspondence requests. Production links and bot replies were
not changed by this documentation update; do not treat those deployment steps as
completed.

### Support-email retention decision supersedes automation proposal

The operator selected manual cleanup rather than Purview/MRM automation. The
current target is the most recently requested 356-day message age, reviewed
periodically rather than guaranteed exact-time expiry. The support address is a
group; subscriber copies need separate attention. The two-volunteer manual
request-handling process remains in place. This resolves the proposed tooling
choice without asserting that mailbox settings were configured.
