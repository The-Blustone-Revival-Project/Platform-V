# Initial account acceptance — 2026-12-12

The implemented scope is two account handlers and transport's explicit guest replay policy. Gameplay and production discovery are not part of this acceptance.

| Check | Outcome |
| --- | --- |
| Go unit/integration tests and vet | Passed for Platform-V and the affected transport project. |
| Linux Go race tests | Passed for Platform-V. |
| SQLite reopen | Preserved credentials; incorrect storage key rejected. |
| Concurrent account creation | Unique PVIDs; deleted account ID reservation cannot be reused. |
| Credential storage and logging | Raw credentials absent from SQLite/WAL scans and service log tests. |
| Two real transport adapters, one session service | Concurrent identical guest requests returned identical credentials; backend account count increased once. |
| New transport context, same device/form | Created a different guest account. |
| Encrypted login | Returned stable credentials; wrong token returned account error 2005. |
| Docker | Image built; Compose started; readiness 200; registration/login and restart persistence passed. |
| Native instrumented client | Guest registration succeeded; subsequent cold launches used persisted credentials and received successful login responses. |

The native test used a separately installed lab package derived from a copy of the installed instrumented APK. Only the copied manifest's package/authorities and local signing changed; native library bytes were retained. The existing instrumented application's data was preserved. Local temporary discovery and real shared-key exchange/transport were used. No original servers were needed.

Native login exposed a compatibility issue during testing: `is_over_write` is a one-byte string containing NUL for false. Validation now accepts that specific ignored field representation; other scalar fields still reject NULs. A regression test covers it.

On cold launch, the client first attempted login with an unconfigured server selection and received 2006, then automatically attempted its configured server and received success. This implementation intentionally rejects unconfigured server IDs; it does not yet provide an account-only login without a selected configured game server.

The lab used resource version zero and `nickname_confirmed=true` to isolate account parsing and persistence. The client advanced to its resource/data-loading UI; no `/lobby/Enter` was observed. This does not validate resource updates, nickname confirmation, game login, gameplay, or the production discovery contract. Auxiliary tracker calls received a temporary authenticated code-3 response because those services are not implemented.

The executable tests live beside the relevant packages. Private lab scripts, APK copies, keys, credentials and request-event evidence remain in ignored local tooling directories and are not distribution assets.

## Internal TLS hardening follow-up

After the initial account acceptance, internal TLS was changed to require TLS 1.3 with `SecP384r1MLKEM1024` hybrid key establishment. Live handshake tests passed in both projects, including rejection of classical-only peers and missing client identities; transport also rejected TLS 1.2. Full Go tests and vet passed after the change.

The updated account image started with Compose-provided mTLS secrets. A Go client using transport's actual TLS configuration helper connected to the account container, verified the negotiated hybrid group, and completed registration plus login with the native NUL-byte form flag. No database migration or credential regeneration was required. The earlier native app check establishes the account wire contract; the follow-up Docker check establishes the updated internal connection. Certificate authentication remains conventional as described in the cryptographic policy.


## OTP lifecycle follow-up

Subsequent policy replaces the initial stable-OTP behavior: successful logins now rotate OTP, while preserving `vs_token`. Tests cover default 30-day expiry, custom lifetime, exact expiry boundary, renewal after expiry, failed-login preservation, persistent expiry, timestamp integrity and automatic legacy-schema migration. Earlier stable-OTP acceptance records describe the previous checkpoint, not current behavior.
