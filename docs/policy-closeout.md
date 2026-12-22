# Terms and Privacy closeout review — December 22, 2026

This refresh supersedes stale implementation statements in the original audit
where explicitly noted. No policies or software were deployed, no mailbox settings
were changed, and no account/chat/feedback records were inspected.

## Subsequent operator confirmations

The operator subsequently confirmed group-only identification as Blustone Revival,
with globally distributed operation; observed Natara's feedback-collection notice
in testing; approved normal channel-specific retention for sensitive reports via
support email/developer DMs; declined proactive age investigations; and selected
version 1 effective January 1, 2027. Provider disclosures were accepted, with the
clarification that Grafana Cloud receives synthetic monitoring data rather than
player personal information through this integration. The private Grafana/Loki
store remains separate. Outlook's reported One Year Delete option supersedes the
earlier 356-day/manual-only assumptions, subject to verifying actual assignment
and group/subscriber-copy coverage. The decision list below records what was
outstanding at audit time; these confirmations supersede it where applicable.
No deployment or policy publication has occurred. Private policy drafts still
retain applicable-rights/basis/transfer and governing-law review fields rather
than inventing operator-specific legal conclusions.

## Publication status

The remaining work is a short set of policy decisions plus a deliberate rollout.
Local fixes do not describe production yet. Runtime inspection confirmed production
still runs the older Chat image without the erasure worker, with feedback closure
marking a row closed rather than deleting it, and instructions permitting display
name credit. PV still runs the earlier image, with no new audit-retention or
service-message configuration. Its support contact still points to GitHub issues.

The public discovery probe returned maintenance code 1002 and no policy URL entries.
The draft policies remain unlinked by that response. This is not proof that no
other website has a link, and no route/configuration was changed by the probe.

## Earlier gaps: current disposition

| Item | Source/test status | What remains |
| --- | --- | --- |
| Public feedback attribution | Fixed locally: only a coarse topic/emotion summary enters guild feedback review; named/raw review is reserved for configured developers' private DMs. | Deploy Chat and verify effective settings. Raw administrative access still needs authorized handling. |
| Closing feedback | Fixed locally: current open row is deleted, matching row ID and submission timestamp. | Deploy; old closed rows already accumulated in production need an explicit cleanup decision/migration. The new close function does not automatically purge all old closed rows. |
| Chat deletion | Worker and PV audience-isolated queue implemented; real local mTLS/bridge integration passed, including partial cleanup/restart/redelivery. Source hashes still match that tested checkpoint. | Deploy both sides, enable exact subscriptions, handle legacy attribution/manual-review gaps. This does not make partner game erasure automatic without their consumer. |
| Conversation retention | Local roleplay transcripts still expire after 30 days since the last scene write. Ordinary Natara conversational context has bounded in-memory lifetime; persistent scene logs are separate. | Describe the distinction, not a blanket no-retention promise. Discord copies remain separate. |
| Administrative audit | One-year configurable expiry and startup/hourly cleanup implemented in PV. | Deploy; current production has no automated expiry. Account deletion intentionally preserves these records until normal expiry. |
| Email fallback | support@vshower.com and two authorized volunteers confirmed by operator. Manual correspondence search/export and cleanup selected; 356-day age target. | Change production support links separately; periodically review group and known subscriber copies. No Purview policy or automatic expiry is promised. |
| Aggregate reports | Coarse thresholded reports have no automatic expiry. | Not treated here as an automatic retention defect. Keep raw pseudonymous collection separate and do not equate a threshold alone with proof of anonymity. |
| Deletion after restore | Queue is local; off-VM deletion journal and replay are not implemented. | Deferred recovery work. Do not claim restores cannot reintroduce old data; keep backups and their limits accurately disclosed. |

## Decisions still needed from the operator

1. **Operator identification.** The private drafts still name Nick Stinger even
   though the preferred candidate wording discussed later is “Blustone Revival,
   an unregistered volunteer group,” with support@vshower.com. Confirm final
   wording and the operator location; do not infer jurisdiction from VM region,
   domain ownership or the PC's time zone. Whether that identification is legally
   sufficient depends on applicable requirements.
2. **Automatic feedback capture.** Local Chat still classifies directed DMs and
   mentions, including questions, into saved feedback without a separate explicit
   submit action. Choose either clear advance disclosure of this behavior or an
   explicit submission flow in the Chat project. Do not describe all retained
   feedback as knowingly submitted through a separate mechanism that does not exist.
3. **Sensitive reports and evidence.** Names may be retained privately for
   harassment investigations, as agreed. Decide who handles those cases, when
   an evidence hold ends, and what happens to identifying evidence afterward.
   Public summaries must not expose victims or allegations through context.
   This does not require a case-management product; a written private procedure
   and periodic review can be sufficient operational tooling.
4. **Underage reports.** Minimum age 13 plus higher local requirements is already
   agreed. Confirm the report/review procedure, temporary access restrictions if
   appropriate, and handling when ineligibility is established. Avoid unnecessary
   collection of identity documents. No age-verification system was audited.
5. **Applicable privacy wording and provider arrangements.** Establish which
   rules apply to the operator/audience, the purposes and grounds for processing,
   request-response requirements, and any transfer arrangements. These are not
   determined by SQLite settings. Confirm OpenAI project retention/region controls
   and relevant provider arrangements before claiming special protections.
6. **Publication details.** Choose the effective date and version when the operator
   approves the final edition. Decide whether to publish English with clearly
   labeled English fallback for other client languages, or wait for reviewed
   translations. The renderer already supports independent locale editions.

Already settled: free service/no ads or purchases, no current donations, multiple
accounts/rerolling, per-game rules and automation policy, minimum age baseline,
public profiles/rankings, promotional publications with no fixed expiry, volunteer
appeals, manual email requests, separate independent operators, no service uptime
promise, and PV-only automatic exports. Do not reopen these without a reason.

A governing-law/arbitration clause is a drafting choice, not a missing software
feature. One possible simplified draft is to avoid naming an exclusive forum or
requiring arbitration, retain mandatory protections, and invite support contact
first. This is a proposal for approval, not an inferred jurisdiction choice.

## New retention details to include

- Pending/blocked erasure deliveries retain minimal recipient identifiers for
  coordination until resolved or explicitly cancelled. Completed/cancelled PV
  deliveries default to 30 days, independently of ordinary five-minute notices.
- Chat's minimal erasure receipts and pseudonymous cutoff barriers are eligible
  for cleanup after 366 days; unresolved receipts remain. These are not anonymous
  merely because they omit raw Discord IDs. They are not full conversation logs.
- Chat/registry operation receipts are pruned after seven days only when a new
  operation is prepared/committed. Idle records can remain longer. This has not
  been converted to guaranteed periodic expiry by the recent queue work.
- Scene transcript retention is inactivity-based. Default in-memory scene/Natara
  activity limits in current local source are 10 minutes idle and 60 minutes
  lifetime, with periodic sweep and allowance for in-progress work. Do not apply
  those RAM limits to transcript files or provider copies.

## Fresh infrastructure findings

Read-only Azure checks reconfirmed Function AppRequests retention of 90 days,
including its effective table setting; profile storage is East US, Standard LRS.
The backup lifecycle is enabled for `platformv-production-backups/pv-` block blobs
and deletes after more than 30 days since last modification, not an exact
creation-time deadline. Snapshot names are unique in the backup script, but
rewriting a blob could reset that modification clock. Deletion is asynchronous.

The latest runtime capture reconfirmed monthly device reporting/minimum 20,
24-hour sliding transport sessions, 15-minute replay cache and five-minute player
notices. The seven-day Loki period and size-bounded container logs remain separate
from Function telemetry. The recovery key now has the separately documented Key
Vault copy; that does not implement deletion replay or a full restore test.

Source-only or unchanged infrastructure facts are not falsely presented as a new
live verification. This pass did not inspect actual telemetry contents, mailbox
contents, provider dashboards or private player records.

## Provider verification limit

Chat uses OpenAI's Responses API with `store:false`. That setting alone does not
establish organization-level Zero Data Retention. OpenAI documents default abuse
monitoring retention of up to 30 days with exceptions and account-specific controls.
Actual project settings and processing region remain unverified. See
[OpenAI data controls](https://developers.openai.com/api/docs/guides/your-data).
The applicable-law fields should describe the operator's actual arrangements,
not assume every jurisdiction has the same rules. See
[privacy-notice contents](https://ico.org.uk/for-organisations/uk-gdpr-guidance-and-resources/individual-rights/individual-rights/right-to-be-informed/).

## Recommended finish line

Approve the six decision groups above; complete the operator edition using
verified facts and chosen processes; deploy and verify the already implemented
privacy fixes and correct support links; then explicitly publish approved policy
URLs. Keep the restore-journal project tracked separately and avoid a promise
that it has been delivered. English fallback must be labeled honestly rather than
represented as a reviewed translation. Do not publish source-audit caveats as a
substitute for either accurate consumer wording or correcting a contradiction.
