# Account providers and management

## Confirmed direction

Guest registration and optional Discord OAuth are implemented. Verified Discord identities are stored separately from PVID, and a credential-proven guest link retains the same game account. Provider acceptance and the native My Info linking UI still need testing; see player-services.md.

Natara, developed separately, will provide account-management functions through Discord direct messages. The intended functions include token revocation, account deletion and account data export (the user's “data checkout” requirement). The optional [player services](player-services.md) iteration now implements the private management endpoints. Natara remains a separate bot implementation, and this is not a claim of completed regulatory compliance.

## Confirmed OTP policy and implementation

Each successful account login generates a fresh OTP and atomically invalidates the previous OTP for that PVID. There is one current OTP per account, shared by all game services using that account authority. Concurrent logins follow last-database-commit-wins: only the last committed OTP remains valid, even if responses arrive in another order. This intentionally preserves the user's reported original cross-game invalidation behavior to avoid unresolved data synchronization issues. The current service implements one application; this policy does not by itself implement multiple game titles or their authorization integrations.

`vs_token` remains stable during ordinary login and freeze; explicit sign-out-all revocation or guest linking replaces it. Failed logins do not rotate OTP. Registration issues an initial OTP, and transport's registration replay cache still returns the original response; a later successful login may have invalidated the OTP inside that historical response. Login itself remains unguarded, so each successful backend execution rotates OTP, including a retry after a lost response.

OTP lifetime defaults to 30 days (720 hours), an absolute server-enforced limit from issuance, configurable using `OTP_TTL`. Validation and gameplay activity do not extend it. Configuration changes affect newly issued credentials after service restart, not existing timestamps. Expired OTP does not prevent account login with valid `vs_token`; that login issues a fresh OTP. A long-running application that outlives its OTP must reauthenticate; seamless client renewal and mid-battle recovery have not been established.

The SQLite schema migrates automatically to store expiry. Back up existing databases first. Legacy credentials without an issuance/expiry timestamp are treated as expired; a successful account login refreshes them. Their PVID and `vs_token` are preserved. New ciphertext authenticates its expiry so timestamp edits alone cannot extend it.

Game services must validate against the current OTP and expiry during protected operations, not only during initial game login. A game-side cache or independently retained authorization can otherwise outlive rotation. The account service's validation function enforces this policy, but the private `/internal/accounts/v1/validate` endpoint is implemented; game-service enforcement still needs integration. Validation returns the current PV display name and photo URL after successful credential verification.

## Remaining management integration

Management must distinguish `vs_token` (account login), OTP (game authorization), and PV transport access tokens (transport encryption context). The implemented sign-out-all operation revokes vs_token and OTP together; it does not revoke the unrelated PV transport access token. The scope of “revoke tokens” must be explicit, including active game authorization and any backend validation caches.

Recommended integration boundary: Natara calls an authenticated, narrowly authorized account-management API; the account service verifies the linked Discord owner and performs the operation. Discord display names or possession of a DM channel alone must not establish PVID ownership. Bot access should not require direct SQLite access or access to account encryption keys. Export/deletion will also need cooperation from the game services and an explicit policy for retained backups and audit records. The private API and retention boundary are documented in player-services.md. Game-service enforcement and real Discord/native My Info acceptance remain outstanding.

Server-enforced expiry and revocation are the relevant security boundary, independent of whether a client discards its copy. See [OWASP guidance](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html). OTP is a reusable game credential here; this reference informs lifecycle controls rather than redefining it as a transport session token.
