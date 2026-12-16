# Recovered nickname-filter inventory and adoption

Read-only source: `D:/blustone-resources/leveldb/BADWORD.db/live.jsonl`.

The recovered list contains 8,859 entries: English 502, Japanese 31, Korean 4,159, Simplified Chinese 4,082 and Traditional Chinese 85. Applying the approved comparison produces 8,258 distinct language/key pairs. Counts do not measure moderation coverage. Extraction and provenance are saved privately under `.tools/nickname-review`; the original database is not bundled. Its decoded word values are combined with Google data in internal/nicknames/badwords.json; source databases and review tooling remain private.

The operator approved wholesale adoption of all entries, including ordinary words, short abbreviations and political names. Per-entry LLM review is no longer required. The latest approved policy uses case-insensitive substring matching against the trimmed, canonically normalized, Unicode-case-folded nickname. The separately hand-curated reserved-name list still uses exact normalized matching and cannot be bypassed by Natara. This decision establishes restoration policy, not the original client's chat-versus-nickname matching behavior. The different language inventories do not establish equal coverage.

Character-name reservation candidates can be collected from the recovered multilingual dialogue alias index. Its 1,211 alias records contain repeated variants and potentially speaker roles, so they are candidates rather than 1,211 verified unique character names. `CHAR_STR.db` TITLE entries are descriptive titles (for example First Ever Hunter), not the character-name catalog. The implemented reserved-name seed contains localized named-character aliases, selected recovered Midgard/Mirage Ruins labels, game-name variants and the known Stinger/nickstinger owner aliases. It is extendable via operator configuration and does not claim every future character or location is covered.

The approved moderation/trusted-Natara design is in [nickname-policy.md](nickname-policy.md).


Google Profanity Words is also imported under `config/nicknames/google-profanity-words`, from pinned community repository revision `0ae3460863120bc671361b9403cc65d5f2075b89`. Its six language files and original MIT license are preserved, with byte hashes and counts in `manifest.json`. The combined filter uses substring matching rather than the upstream library's whole-word matcher. The service embeds the combined data for runtime nickname enforcement.
