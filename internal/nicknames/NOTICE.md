# Nickname dictionary provenance

`badwords.json` combines the supplied Blustone 2.8.0.1 `BADWORD.db` export
(8,859 source entries across EN/JA/KO/SC/TC) with the six community-maintained
Google Profanity Words language files vendored under
`config/nicknames/google-profanity-words`. Source entries are retained; equivalent
keys and empty values are deduplicated/ignored in memory. The import manifest
records the Google project's pinned revision and byte hashes. Its MIT copyright
and permission notice is included there and in the Docker image. No upstream
JavaScript matcher is used.

The recovered Blustone dictionary is existing game data supplied for this
restoration, not newly authored GPL source. The software license does not claim
to relicense the original game's data. No original database or client code is
bundled here.

`reserved.json` is a separately maintained exact-name policy. Its initial entries
come from named base-character dialogue records and their localized speaker
aliases, the recovered UI labels for Midgard, Midgard Market, Midgard Ice Fishing
Area and Mirage Ruins, the attested Midgard Snowfields name, game-name variants,
and the operator's Stinger/nickstinger aliases. Upgrade-item labels, unresolved
placeholders and awakened title-only records are excluded. This is an initial
catalog, not a guarantee that every location or future character is covered.
`NICKNAME_RESERVED_FILE` adds operator-reviewed entries without weakening this
built-in list. All entries apply independently of UI language.
