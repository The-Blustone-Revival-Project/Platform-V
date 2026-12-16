# Change log

## Unreleased

- Fix maintenance animation cache-eviction reload loops with persistent image layers and a regression covering cache loss, unavailable image origins and motion preferences.
- Make all localized/fallback maintenance resource and language links work under nested static-hosting prefixes; add a root/prefix browser regression.
- Accept nickname approval in registry startup scope validation, allow an empty registry-backed directory without weakening static configuration checks, and add an mTLS readiness probe command.
- Add a comprehensive Natara chatbot implementation handoff covering existing APIs, workflows, permissions, retries and integration boundaries.

- Give unlinked accounts the recovered shared default photo; copy Discord custom/default avatars for linked accounts, support explicit Natara refresh and keep the shared asset outside user-photo cleanup.

- Implement authenticated native nickname confirmation and trusted Natara assignment with Unicode-normalized atomic uniqueness, combined bad-word substring filtering, mandatory exact reservations, per-account confirmation and documented migration.

- Use the original Blustone app icon in account-site headers and browser tabs; replace internal Platform-V/PV names with Blustone in all player-facing localized pages.

- Brighten login, completion, export and support pages across all five languages to match the My Info palette, including light browser controls and theme colors.

- Add opt-in, period-scoped device collection at successful account authentication, configurable calendar periods/minimum counts, key/data expiry, immutable aggregate-only reporting and a separate Grafana dashboard.

- Clarify GPL-3.0-only licensing, include the license in the static-web image, and refresh deployment documentation, feature status, navigation and lifecycle comments for publication.

- Add optional Grafana/Loki/Alloy monitoring, a provisioned Platform-V dashboard and a shared-Transport monitoring overlay; retain independent basic Docker logging.
- Normalize request metadata, record logical native/OAuth outcomes and configurable process summaries, omit Discord actor IDs from stdout, and document log privacy/retention controls.

- Remove partner email sending, queues, templates, delivery configuration and server-email fields. All exports and deletion operate on PV data; partner API integration is deferred.

- Add 30 independent localized static documents across five languages, language-aware discovery/OAuth/browser routing, and static maintenance text without a runtime translation dictionary.

- Simplify maintenance hosting to directly editable static files with stable asset names and no build toolchain or duplicate artwork.

- Add portable static login/My Info/completion/export/support pages, optional Caddy hosting and the existing localized maintenance frontend with preserved source/artwork.
- Add short-lived browser sessions, explicit guest Discord linking, confirmed deletion and PV-only signed export handoffs; keep private APIs off the public web proxy.

- Add optional PV-signed personal-data exports with stored JWS packages, dedicated keys and offline authenticity verification; no import feature.

- Add Natara server ownership, language ordering, maintenance scheduling, health status and promotion management.
- Add linked Discord player lifecycle, copied profile images/display identity, account freezing, PV export/deletion and Natara notifications.
- Add scoped mTLS PVID/OTP validation and a TLS-capable Natara reference client.
- Implement GetBaseInfo with exact installed resource-version echo and live registry/maintenance settings; retain world resource requirements at login.
- Finalize account denial responses using authenticated code 3 and non-fabricated registration failures.
- Add an encrypted Natara pull outbox with opt-in DM notices, worker leases/acknowledgements and configurable five-minute expiry.
- Document public/private service deployment and transport integration. Live provider/gameplay acceptance remains separate.
