# Nickname API

One account nickname is authoritative for native Login, My Info, data export and
PVID/OTP validation. Discord OAuth does not import or manage nicknames. Guests
choose through the existing game flow; Natara can rename linked accounts. The separate bot implements its own LLM review/UI.

## Native confirmation

`POST /account/ConfirmNickname` is a protected public transport route forwarded
to the private account backend. Send an encrypted form through Transport using
the existing access-token/shared-key protocol. The decoded form contains
`app_code`, `app_ver`, `market`, `platform=1`, `pvid`, `otp`, and `nick_name`.
This implementation requires current PVID/OTP; transport authentication alone
does not authorize changing an account name. Missing OTP is rejected even though
some secondary reference-server examples omit it. Duplicate scalar fields,
query parameters, invalid form encoding and oversized forms are rejected.

Success is one envelope:

```json
{"result_code":1,"ret_data":{"nick_name":"Chosen spelling"}}
```

| Code | This implementation's meaning |
| --- | --- |
| 1 | Confirmed, or retry of the same normalized confirmed name. |
| 2 | Malformed request/application/platform fields. |
| 3 | Missing, invalid, expired, revoked or frozen PVID/OTP. |
| 14 | Storage/configuration unavailable; no successful assignment claimed. |
| 2011 | Missing, too short or blocked. The client prompts for a name. |
| 2012 | Too long. |
| 2017 | Taken or reserved. The client reports that the name is in use. |
| 2025 | Whitespace. |
| 2026 | Invalid characters. |
| 2027 | This account already confirmed a different name. |

Failures use object `ret_data`, without echoing credentials or the rejected
nickname. The Android nickname callback (ELF 0x115debc) selects its own localized toast
from the result code and returns to entry on these name errors. Only 1 and
2027 advance the tutorial. There is no custom message field, too-short toast
or server-side word-filter toast. A local word check may stop input before
PV sees it. The popup requests a standard toast (ELF 0x16c0fa0), which
passes 1.8 seconds to the scene. Visibility during the tutorial still needs
live client verification. Test a taken name, a reserved name, a space and
a 13-character name, then confirm a valid name without restarting.

Login/RegisterGuest now return `nickname_confirm` from account state, not the
legacy global JSON flag. New accounts and migrated legacy spellings remain
unconfirmed until explicit confirmation. Native confirmation is an initial-name
operation; explicit later changes use Natara. Transport's Platform-V profile
sets protection on, `response:envelope`, and replay guard off. Identical native
confirmation retries are handled by the account transaction itself.

## Rules and data

Trim surrounding Unicode whitespace, normalize NFC, full Unicode case fold and
normalize NFC again for comparison. Store the trimmed player spelling for
display. Canonically equivalent accents and case variants collide. Different
alphabets' lookalike characters are not equated.

New names and changes require 2 to 12 Unicode code points in the submitted
spelling. Whitespace anywhere, invalid UTF-8, controls, formatting characters
and replacement characters are rejected. Existing names remain unchanged.
Authenticated retries of confirmed names return the original spelling.
Renaming releases the old name and ends the exception.

The combined recovered/Google bad-word lists match **substrings** without word
boundaries after normalization; `bone` blocks `BoneHunter`. All source languages
apply to every account. Empty entries never match. Literal matching does not
add regex, transliteration or fuzzy rules. Natara may override this content
filter after its own contextual review.

Square brackets are reserved anywhere in player-chosen names, including a
single unmatched bracket, fullwidth and vertical forms, and the Unicode
square-bracket symbols in `internal/nicknames/reserved-characters.txt`.
This covers all staff tags. Natara cannot override the rule. Existing names
remain unchanged. `Stinger` follows the ordinary availability rules.

Set `NICKNAME_RESERVED_CHARACTERS` to additional literal characters, for
example `#★` to reserve either character anywhere. Each Unicode code point
is independent. No separators or pattern syntax are needed. Restart PV
after changes. The setting cannot remove the bundled square-bracket rules.
Compatibility normalization for brackets does not change nickname uniqueness.

The separately maintained reserved list matches **exactly** after normalization.
It is mandatory even for approved Natara assignments. The initial bundled list
contains named character aliases, selected localized locations, game-name
variants and nickstinger. See the source [notice](../internal/nicknames/NOTICE.md).
It is an initial catalog, not exhaustive coverage of every future game resource.

To add reviewed names, set `NICKNAME_RESERVED_FILE` to a UTF-8 JSON array, for
example `/config/nicknames/reserved.example.json`, and recreate the account
service. The base Compose config directory is already mounted read-only. Additions
cannot remove built-in reservations. Entries affect future assignments; they do
not silently rename existing accounts. Both matchers run entirely locally.

## Natara integration

Use the private mTLS listener and `X-Discord-User-ID` asserted from the actual
authenticated Discord interaction, as described in [player services](player-services.md).
The actor must already have a linked account. Every operation below requires
`manage` scope and an `Idempotency-Key`; there is no registry `If-Match` header.
Retry with the same key and exact request bytes to recover the original receipt.

| Method and path under `/internal/natara/v1/players/` | Request | Purpose |
| --- | --- | --- |
| POST `me/nickname/availability` | `{"nickname":"Candidate"}` | Apply ordinary filters and check claims; does not reserve. |
| PUT `me/nickname` | Nickname plus approval metadata below | Trusted LLM-reviewed assignment; also requires `nickname_approve` scope. |

Availability returns `{"data":{"nickname":"Candidate","available":true}}`.
A false value means another account owns that name. The current account's own
claim is available to itself. Blocked/reserved/invalid names return an error,
not an availability promise. Natara may still review a bad-word rejection and
use the trusted assignment path. A prior availability response never replaces
the atomic uniqueness check during assignment.

Example trusted request (the example illustrates overriding `bone`):

```json
{
  "nickname":"BoneHunter",
  "approval":{
    "decision_id":"interaction_123_decision_1",
    "model":"gpt-6.3-astra",
    "policy_version":"nickname-policy-v1"
  }
}
```

`decision_id` is a 1–128 character operation label using letters, digits, `_`
or `-`. Model/policy labels are nonblank and at most 64 codepoints without
controls. They are audit provenance, not a request for PV to call the model.
Keep prompts and chain-of-thought out of this API. Only the authorized service
can assert approval; public callers cannot select an override flag.

Add `nickname_approve` to Natara's exact certificate URI SAN entry in
`NATARA_IDENTITIES_FILE`, alongside `manage`, and restart PV. The shipped example
grants it to the Natara identity. Other trusted certificates, including those
with only `manage` or `validate`, do not inherit this privilege. This is the
same private listener, trust chain and hybrid TLS setup already used by Natara.

Assignment success:

```json
{"data":{"nickname":"BoneHunter","display_name":"BoneHunter","nickname_confirmed":true}}
```

Handle 403 `nickname_approval_scope_required` by fixing the service certificate
scope; do not fall back to a public override. Handle 409 `nickname_taken` by
asking the player for another name. Handle 422 `nickname_reserved` by choosing
another name: LLM approval cannot override it. Other name errors include
`invalid_nickname`, `nickname_length`, `nickname_space` and `nickname_blocked`. Missing/invalid
approval metadata is rejected. A lost reply is retried with the same operation
ID; changed bytes with an old key return an idempotency conflict. Normal player
authorization, linkage, size and JSON validation still apply.

## Storage and existing accounts

A SQLite UNIQUE constraint on normalized keys reserves names in the same
transaction as assignment and its command receipt. Existing generated or legacy
spellings are also reserved, so a confirmed name cannot impersonate another
account's current placeholder. Migration preserves spellings, marks legacy names
unconfirmed, and stops with a non-identifying error if two legacy spellings
normalize to the same key. Resolve that collision explicitly before upgrading;
no automatic suffix or silent rename is performed. Back up the database first.

Previously stored Discord display names and overrides remain historical metadata;
they no longer replace the account nickname. Deletion erases the nickname claim
and releases the name, while the PVID remains permanently reserved. Approval
provenance is stored in the database; nickname/credential bodies are not written
to request logs. No new public deployment or real Discord test is required to
exercise the handler tests; gameplay acceptance remains separate.
