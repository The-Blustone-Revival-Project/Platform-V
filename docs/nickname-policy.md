# Unique player nicknames

Approved policy, implemented 2026-12-16. See [nickname API](nicknames.md) for routes, authentication, response codes and migration.

## Comparison

Nicknames are unique across the account service. Preserve the player's chosen spelling for display. Compare a separate key formed by trimming surrounding Unicode whitespace, applying Unicode canonical normalization (NFC), full Unicode case folding, and NFC again. Canonically equivalent composed/decomposed text and case variants collide. This does not equate visually similar characters from different alphabets. Validate nickname content separately from equality. Reserve the comparison key atomically in persistent storage so concurrent requests cannot both succeed.

## Account flows

- A guest reaches the game's existing nickname-selection flow before SNS linking. ConfirmNickname must validate the name and reject an already reserved comparison key. Linking Discord retains the confirmed nickname.
- Natara can change a linked player's nickname. Availability checks may help the UI; the final account/name write must recheck and reserve atomically.
- Natara may recommend the player's Discord display name when it is valid and its comparison key is available. This is a suggestion for the player to choose, not an automatic import. The final confirmation must recheck and reserve the name atomically; a preliminary availability check does not reserve it. Conflicts return the player to name selection; do not invent a suffix or silently rename them.
- Later Discord display-name changes do not change the confirmed Blustone nickname. Explicit nickname changes, if exposed, require the same uniqueness enforcement.
- The hosted Discord login/OAuth flow authenticates the player and does not select, import or manage nicknames. Do not add a nickname-selection page or conflict-resolution step to that flow. Nickname selection belongs to the existing game flow or an explicit Natara rename.
- The identity returned to game services, My Info and native account responses must use the same confirmed nickname. Remove automatic fallback/reset behavior that could replace it with a duplicate Discord name.

## Implementation requirements

The recovered native builder sends PVID/OTP/nick_name; its success callback consumes ret_data.nick_name and marks confirmation. The service requires current PVID/OTP and returns code 2017 for duplicate names. Per-account confirmation replaces the global setting. Existing spellings are reserved during transactional migration without automatically confirming them. A normalized collision stops migration for explicit resolution rather than silently renaming players. Native UI acceptance of the new handler remains a later client test.

New names and changes require 2 to 12 Unicode code points with no whitespace, controls, formatting characters or replacement characters. Existing names remain valid until changed. Deletion erases the account claim and releases its name; PVID reservations remain permanent.

## Content filtering and trusted Natara assignment

Adopt the recovered BADWORD.db list wholesale, including political names, ordinary words and short entries, and merge the imported Google Profanity Words lists into the same bad-word filter. No per-entry LLM curation or operator review is required before adoption. Preserve source/language provenance; deduplicating equivalent comparison keys does not remove any matching coverage.

Use case-insensitive substring matching for bad-word entries after the same surrounding-whitespace trimming, NFC normalization and full Unicode case folding used for uniqueness. Apply all source language lists regardless of the player's selected UI language. Do not impose word boundaries: a listed `bone` rejects `bone`, `Bone`, `BONE` and `BoneHunter`. Entries are literal strings, not regexes. Do not add fuzzy, transliteration or leetspeak matching. Ignore empty normalized entries rather than allowing them to match every name.

The Google data is vendored at `config/nicknames/google-profanity-words` with its upstream MIT license, pinned commit and SHA-256 manifest. `tools/import_google_profanity.py` reproduces the import without installing upstream code. This is a third-party community project named Google Profanity Words; its name is not evidence that Google maintains or endorses this integration. Only its data is imported; its library's whole-word matching behavior is not adopted. The combined matcher is embedded in the service; startup loads optional reserved-name additions.

Maintain a separate configurable reserved-name corpus for Blustone character names, game locations, the game name and the platform owner's names/aliases. Build game-name candidates from recovered localized sources and distinguish actual names from descriptive titles, item labels and speaker roles. Use the same exact normalized, case-insensitive matching for reserved names; do not block longer nicknames solely because they contain a reserved name. Owner aliases must be supplied/confirmed rather than inferred from a Discord account.

Natara may approve a player-selected name through its configured LLM and submit a trusted assignment without a second content review by PV. Natara may make contextual judgments about names such as bone and BoneHunter, including approving or rejecting a name irrespective of the automatic bad-word verdict. The trusted assignment path bypasses only the combined recovered/Google bad-word filter/content-review verdict. PV must always enforce the separately hand-curated reserved-name list, atomic uniqueness and structural/native-format validation, including for Natara-approved names. Natara cannot override a curated character, location, game or owner-name reservation. It is a privileged private operation, requiring an explicitly authorized mTLS service identity and authenticated initiating player/account context; a public client cannot opt into it with a request flag. Record decision provenance such as service, policy version and model/decision identifier without retaining model chain-of-thought. An LLM outage does not implicitly produce an approval.

PV reserves both square brackets, including Unicode variants, anywhere on both paths, including approved renames. See [nickname configuration](nicknames.md) for additional character reservations.

The ordinary game ConfirmNickname path uses the combined bad-word substring filter and curated reserved-name exact filter. The trusted Natara path uses its own content judgment instead of the combined bad-word filter, but PV still applies the curated reserved-name filter. Both ordinary and trusted assignment paths share one atomic normalized uniqueness authority. No separate Natara uniqueness namespace or check-then-write shortcut is allowed. The legacy display-name assignment route has been removed; use the reviewed Natara nickname route or the native ConfirmNickname flow.

Nickname reuse is approved: renaming releases the previous normalized name, and account deletion releases its nickname claim. Permanent PVID reservations are retained.
