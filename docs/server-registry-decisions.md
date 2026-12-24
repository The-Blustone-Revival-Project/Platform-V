# Server registry decisions

Approved design, recorded 2026-12-13. The registry, Natara management API and health worker are now implemented behind explicit enablement. See [the integration guide](natara-api.md) for the executable contract, deployment settings and boundaries.

## Authority and ownership

Natara is the primary user interface for these interactions, through Discord. Natara and PV are internal services and their management API will use mTLS. PV stores and enforces authorization; Natara identifies the initiating Discord user and presents the permitted operations. mTLS authenticates Natara, not the human user independently: Natara remains trusted to supply the correct actor identity. Use stable Discord user IDs rather than display names.

A PV Owner elevates a user to the Server Owner role. Once elevated, that user may register servers and manage the records they own, without separate PV approval for each registration. Elevation does not grant access to other owners' records. A PV Owner may reassign a server to another owner and administer platform settings. This supersedes the earlier suggestion that a PV Owner must create or approve every server record.

| Operation or setting | Authority |
| --- | --- |
| Elevate a user to Server Owner | PV Owner |
| Register servers | Elevated Server Owner, for their own records; PV Owner |
| Manage server URLs, resources, languages and localized presentation | Owning Server Owner; PV Owner |
| Reassign server ownership | PV Owner |
| Declare or clear manual maintenance | Owning Server Owner; PV Owner |
| Declare Crowded | PV Owner |
| Grant or extend New status | PV Owner |
| Language-group order and per-language server order | PV Owner |
| Explicit per-language preference and platform fallback | PV Owner |

Crowded is a platform-controlled popularity signal, not a server owner's capacity warning or an automatic inference from health-check latency. New is a platform-controlled promotional designation.

## Server records

The planned registry records these properties:

- A PV-generated, immutable positive sequential server ID, starting at 1 and never reused. ID 4 is not reserved: the client's recommendation constant is state 4, not server ID 4.
- The owning Discord identity.
- Supported listing languages; a server may advertise in multiple languages.
- Localized names and descriptions.
- The public client-facing transport URL.
- Resource manifest version and resource download base URL, using the updater's expected manifest/package layout. Distinct resource manifests require globally distinct, nonzero stamps.
- A health-check URL.
- A nullable manual-maintenance start date/time, PV-controlled Crowded status, and PV-granted New status with an optional expiration timestamp.

Private backend routing and secret references belong in deployment/internal configuration; they are not public server-list data.

## Language ordering and preference

Platform settings hold the language-group order and a separate server order for each language. The client-preferred language group appears first, followed by the remaining configured language groups. Within each group, use that language's platform-controlled server order. A multilingual server appears only once: skip IDs already included in an earlier group. Rulesets and custom content are expected to be the principal differences between worlds; language does not create a separate server identity.

Exactly one effective preferred server is selected per configured listing language. A preferred flag is conceptually language-specific; changes must be atomic so two servers cannot both be preferred for one language. When exactly one server advertises support for a language, it is implicitly preferred. Otherwise use the PV Owner's explicit preference, then the PV-configured fallback preferred server when no matching choice is available. The platform fallback server is selected by a PV Owner. Recommendation does not force an override of the client's saved selection.

Maintenance or health transitions do not automatically reassign preference. They change availability, not ownership of platform promotion decisions.

The native BlueStacks selector was verified to display `app_srv_list` encounter order independently of server ID, name-list order and recommendation. PV can therefore flatten these language policies into the response list without changing IDs. The client displays a two-column list; language-group headings were not established. See [ordering and state validation](server-order-validation.md).

## Health checks and maintenance

Approved defaults, all configurable:

| Setting | Default |
| --- | --- |
| Poll interval | 30 seconds |
| Request timeout | 5 seconds |
| Consecutive failures before unhealthy | 2 |
| Consecutive successes before recovery | 2 |

The planned probe is an HTTPS GET, with HTTP 200 indicating readiness. Authentication, if required, uses separately configured secret/certificate references. PV will constrain permitted probe destinations rather than treating an owner-provided URL as unrestricted internal network access.

After the failure threshold, the server is automatically presented as Maintenance. Recovery after the success threshold clears only health-triggered maintenance. It must never clear manual maintenance. Store the manual-maintenance start date/time and observed health separately, so a passing probe cannot override an owner's maintenance declaration. An absent start means no manual maintenance; a full RFC3339 date/time with timezone schedules indefinite maintenance at or after that instant, continuing until cleared. The start replaces the previous stored flag. Moving it into the future releases any current manual maintenance until then. Effective state is evaluated at request time, including catalog and account admission; no automatic end or game-process shutdown is implied. Crowded status is never inferred from a health result.

## Display state and New expiration

Creating or re-registering a server never grants New status automatically. Only a PV Owner may grant, renew or clear the designation. This prevents an owner from repeatedly registering the same server under fresh IDs to obtain promotion.

A PV Owner configures the default New lifetime. An unspecified per-grant expiration means **no expiration** and remains until a PV Owner clears it. The API distinguishes this from explicitly requesting the platform default (`expiration_mode: default`); an unset platform default also means no expiration. Store unlimited expiry as absent, not an invented date. A finite grant clears automatically at its expiry. Changes to the platform default do not rewrite existing grants.

The effective display precedence is **Maintenance → Crowded → New → Normal**. Manual or health-triggered maintenance takes precedence. A stored New designation that is unexpired or has no expiration can remain while its badge is temporarily hidden by a higher-priority state; any finite lifetime continues to elapse.

Observed client state values are 1 Normal, 2 Normal with New badge, 3 Crowded, 4 Normal with recommendation derivation, and 5 Maintenance. Project effective presentation to the supported wire state, while emitting the language-specific recommendation through the explicit `recommend_server` client option. State 0 had no marker and is not assigned an invented operational meaning.

## Deferred but retained

| Item | Follow-up requirement |
| --- | --- |
| Login data ownership | Decide the real source and scope of purchase/account counters and related login metadata. Current empty/zero defaults remain the initial implementation; deferral does not establish them as final semantics. |
| Client-safe account errors | Complete error-specific login and guest-registration response structures and native failure tests. Some callbacks parse data before success checking, so a universal null-data response is not established as safe. |

These items remain open work. They are not waived, completed, or prerequisites for recording the server-registry model.


## Operator agreement acceptance

See [operator agreement workflow](operator-agreement.md). Natara retrieves the
versioned agreement at `GET /internal/natara/v1/operator-agreement` and records
explicit current-owner acceptance per server using
`PUT /internal/natara/v1/servers/{id}/operator-agreement`. PV enforces this before
online eligibility; existing worlds are not grandfathered. Full settings updates
must preserve `operator_agreement`. Bot UI and production rollout are separate.


## World-specific page links

Owners can register, read and PATCH the five optional `web_links` destinations
through the existing server endpoints. Nested null clears a link; omitted keys
are preserved. Customer service falls back to PV support. See the complete
[Natara workflow and login projection](world-web-links.md). Platform policy and
account-page URLs remain outside these owner overrides.
