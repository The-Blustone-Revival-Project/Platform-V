<!-- SPDX-License-Identifier: CC-BY-SA-4.0 -->
# Service-policy templates — first review draft

These documents are reusable starting points for independent operators of the
software. They are **not in force**, have not been deployed, and are
not a determination that a deployment complies with every applicable law.

- [Terms of Service](TERMS.template.md)
- [Privacy Policy](PRIVACY.template.md)
- [Recorded decisions](../policy-planning.md)
- [Deferred implementation work](../../TODO.md)

## Readable static HTML

The checked-in web resources include [Terms](../../web/site/policies/terms.html)
and [Privacy](../../web/site/policies/privacy.html) with readable typography, a
table of contents and visible template/unfinished-field markers. They use local
assets and system fonts, work without JavaScript, and can be opened directly or
served below a nested static prefix. No website build is required to host them.
The policies folder includes its own license and assets.

The [example discovery config](../../config/discovery.json) supplies native keys
`rules_service` and `rules_privacy` at `/policies/{locale}/terms.html` and
`/policies/{locale}/privacy.html` on `accounts.example.invalid`. Discovery selects
`en`, `ko`, `ja`, `zh-CN` or `zh-TW` from the native language code, including during
maintenance. Each locale has separate static HTML and a language selector. Until
a translation exists, its page explicitly shows the English text and labels its
actual document language as English; language-specific routing is not a claim
that the policies have been translated. No browser rewriting or redirect is used.
Operators must replace the example host and complete their own policies before
deployment. The original root English pages remain available for review.

For authoring, the Markdown drafts remain the source. An optional renderer keeps
the checked-in HTML in sync:

```sh
python tools/render_policy_pages.py
```

It uses `markdown-it-py`, pinned in `tools/requirements-policies.txt`; this is a
development dependency only. The current environment already has it installed.
Use `--source-dir`, `--output-dir` and `--edition review` to render a separate
private operator edition. The tool does not upload pages or edit discovery.
Retain script-free policy pages separately from the account-page application.

To provide a translation, place the corresponding `TERMS.template.md` and/or
`PRIVACY.template.md` in an `en`, `ko`, `ja`, `zh-CN` or `zh-TW` subdirectory of the
source folder, then render. Each missing document falls back independently to the
root English source with an explicit notice. The generated files are independent
static pages; operators may also localize layout and navigation directly for their
published edition. Do not remove a fallback notice or change its document language
unless that page really contains the translated policy.

## Complete an operator edition

1. Identify the actual operator and covered services/domains. A volunteer group
   name is not a substitute for establishing who decides how personal data is
   used. Hosting, contributing code and operating a game server can be different
   roles. Name multiple responsible parties where that reflects actual decisions.
2. Replace every `{{PLACEHOLDER}}` with accurate deployment details. The operator's
   jurisdiction, applicable rights and governing-law wording need separate review;
   a server's Azure region does not determine them by itself.
3. Keep only enabled features. Optional account-assistant, device-analytics and export
   signing descriptions must match reality. Remove unused descriptions and their
   fields rather than leaving a misleading claim that a feature is operated.
4. Specify recipients, processing locations, logs, retention and backup deletion.
   Application log redaction does not control Discord, AI-provider, CDN or host
   logs. Do not claim ordinary chat is unretained without checking all those paths.
5. Publish working contact/request instructions. Discord is the agreed standard
   support channel, without a mandatory email feature. Verify that people can
   actually make applicable privacy requests, including when unable to sign in or
   use Discord. Do not invent an email address or claim an unbuilt contact route.
6. Confirm eligibility/parental requirements, moderation, promotional use and any
   local privacy requirements for the operator's audience. These drafts do not
   choose a universal legal basis or insert forced arbitration, a liability cap
   or indemnification as a settled operator decision.
7. Review both documents together, remove draft labels, set effective date/version,
   publish stable policy URLs and change their cross-links to those actual URLs.
   Confirm the client can find and present the policies appropriately. Merely
   committing a template to Git does not implement user notice or acceptance.
8. Retain attribution, licensing and source provenance. Translate the completed
   edition after substantive review; do not suggest the English draft is already
   available in all five supported languages.

## Account-assistant identity

The reusable policy text calls the bot the **account assistant**, without assuming
its name, gender or profile photo. `{{ASSISTANT_DISPLAY_NAME}}` is an optional
operator-facing display-name substitution: insert the local name or remove the
parenthetical name entirely. The provider/retention field is
`{{ASSISTANT_MESSAGE_PROCESSING_PROVIDERS_AND_RETENTION}}`. Operators can use a
different persona without changing the stated data-handling obligations. For the
present Blustone Revival edition, the assistant is Natara; that name appears only
in the deployment-specific review and discussion defaults below.

## Blustone Revival discussion defaults

These are review inputs for the present operator, not rules binding independent
deployments. They are not all verified implementation guarantees.

| Field | Current discussion |
| --- | --- |
| Service/group name | Blustone Revival; the game remains Blustone. |
| Operator | For the current account platform: Nick Stinger, operating under Blustone Revival. Blustone Revival is an unregistered volunteer group without a controlling leader role. Working contact details and other independently responsible operators remain to be identified. |
| Location/law | US is provisional for that operator. State, applicable law and dispute process are undecided. Volunteers/hosts may be elsewhere. |
| Account deletion | Normal intent: retain accounts, including inactive accounts, unless the player requests deletion through Natara. Retain discretion to delete without advance notice, subject to applicable law. Preservation/recovery is not guaranteed. Verify available guest self-service wording too. |
| Support and appeal | Discord; any volunteer developer can be approached for a Blustone Revival-operated service restriction, with Natara directing players. No response-time promise. |
| Policy changes | Discord announcement and updated policy pages; no individual-message promise. Independent operators choose their own process. |
| Funding | Free, no purchases/advertising; donations not accepted. Possible later purposes: operating expenses and IP licensing/acquisition. Revisit before collecting donations; do not claim existing IP permission. |
| Profiles/promotion | Public nickname/photo, including highlighted champions/leaderboards and service promotion. Discord identity is not a public field. Do not imply endorsement or separately market a player's photo. |
| Feedback | Original feedback private; summaries reworded respectfully, names and identifying details omitted, emotional tone described; may be shared with developers and publicly in Discord group chats. Retain until marked addressed; verify active deletion, original access controls and backup expiry. Suggestions usable without payment/credit. |
| Game policies | Each game operator chooses rulesets, changes/resets and automation policy. Its news page is the expected communication channel, subject to confirming client behavior. |
| Exports | PV-only today; signing review and future game-data cooperation are separate follow-ups, not restoration promises. |

## Publication gates still open

- Operator identity, working contact, location and jurisdiction-specific wording.
- Actual feature settings, infrastructure/provider inventory and retention values.
- The account assistant's ordinary conversation retention, external AI processing, feedback
  access controls and deletion when marked addressed. This requires checking the
  separately maintained bot; a desired policy is not evidence of implementation.
- How requests concerning public promotional appearances will be handled. The
  Blustone Revival operator selected no fixed expiry, including third-party
  YouTube/social-media publications; account deletion does not automatically
  remove published material. Applicable privacy rights remain separate.
- Backup expiry and how deletion is reconciled on restore; there is no universal
  promise of immediate deletion from all historical backups.
- Children/eligibility handling and usable privacy-request contact arrangements.
- Final terms presentation, acknowledgement, notices and localized editions.

## Attribution and license

Adapted from [Automattic's Legalmattic](https://github.com/Automattic/legalmattic),
revision `79db26dbedd0d7fc61f55b0f730f9f06898fbc65`. The original terms/privacy
sources and hashes are recorded in [sources.json](sources.json). Changes replace
the commercial publishing context with volunteer-operated online services and add
independent game operators, guest/Discord accounts, conditional account-assistant feedback,
public rankings, deployment-specific retention and current export limits.

The templates and this operator guide are licensed under
[CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/), with the full
upstream license in [LICENSE.txt](LICENSE.txt). Attribution is to Automattic for
the source documents and Blustone contributors for the adaptation. No endorsement
is implied. When adapting or translating, retain attribution, identify changes
and comply with the license's ShareAlike requirements. This license concerns the
document text, not players' data, the game assets or permission to operate a game.
The software remains GPL-3.0-only.

## Implementation audit gate

Read the [player privacy audit](../policy-audit.md) before adopting these documents. Intended feedback confidentiality/deletion and ordinary-conversation handling do not currently match all Chat behavior. Do not turn desired protections into published factual claims until the relevant implementation is corrected or a different policy is expressly approved.

## Support email and export scope

If the operator offers email, complete `SUPPORT_MAILBOX_ACCESS_AND_RETENTION`,
including who may read it and whether expiry is based on message date or case
closure. Keep deployment-specific addresses and periods out of the reusable
edition. See [the manual procedure](../support-mailbox.md). No Outlook integration
is required or implemented. Do not present the platform-only ZIP export as a complete
mailbox/Chat export. Check effective mailbox/provider retention before publishing
claims about automated or permanent deletion.

## Current closeout review

The [refreshed review](../policy-closeout.md) supersedes earlier audit findings
where noted. Distinguish tested source fixes from production before adopting
policy text. The operator edition remains private and undeployed.
