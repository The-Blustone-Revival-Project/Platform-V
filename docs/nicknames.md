# Nickname API

One account nickname is authoritative for native Login, My Info, data export and
PVID/OTP validation. Discord OAuth does not import or manage nicknames. Guests
choose through the existing game flow; Natara can collect a choice during its
account-creation workflow. The separate bot implements its own LLM review/UI.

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
| 2011 | Invalid characters, bad-word substring or exact reserved name. |
| 2012 | Empty or over-limit name. |
| 2017 | Another account already owns the normalized name. |
| 2027 | This account already confirmed a different name. |

Failures use object `ret_data`, without echoing credentials or the rejected
nickname. These restoration error choices follow the recovered result-code
catalog. The recovered callback consumes the nickname and sets confirmation on
success; live native UI acceptance of this new handler has not yet been run.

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

Names must be 1–64 Unicode codepoints and at most 254 UTF-8 bytes. Invalid UTF-8,
controls, Unicode formatting characters (including invisible/bidi controls) and
replacement characters are rejected. Internal ordinary spaces are allowed.
These are explicit restoration bounds retaining the prior service display-name
limit, not a claim about the original client input limit.

The combined recovered/Google bad-word lists match **substrings** without word
boundaries after normalization; `bone` blocks `BoneHunter`. All source languages
apply to every account. Empty entries never match. Literal matching does not
add regex, transliteration or fuzzy rules. Natara may override this content
filter after its own contextual review.

The separately maintained reserved list matches **exactly** after normalization.
It is mandatory even for approved Natara assignments. The initial bundled list
contains named character aliases, selected localized locations, game-name
variants and Stinger/nickstinger. See the source [notice](../internal/nicknames/NOTICE.md).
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
| PUT `me/display-name` | `{"display_name":"Candidate"}` | Legacy alias using ordinary bad-word filtering; no override. Null/reset is rejected. |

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
`invalid_nickname`, `nickname_length` and `nickname_blocked`. Missing/invalid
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
