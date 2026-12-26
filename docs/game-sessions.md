# Game sessions

An account owns a PVID and platform login credential. Each game login selects one world. A world has one immutable numeric registry ID even when it moves to another machine. Multiple replicas use the same world identity.

## Configuration

The default `LOGIN_EXCLUSIVITY=game` permits simultaneous logins to different titles. A second login to the same title replaces its OTP, selected world and transport association atomically. In `platform` mode, a successful login also removes that account's other game sessions. Changing the setting affects subsequent logins. An account freeze, credential reset or deletion invalidates every game immediately. Ordinary login preserves the platform credential.

These optional entries extend the servers file. Replace the adapter URI with the one on the dedicated platform backend client certificate.

```json
{
  "app_code": "_SR",
  "transport_identities": ["spiffe://blustone.local/adapter-a"],
  "game_apps": {"7": "_OTHER"}
}
```

- Keep the existing server directory or registry. Omit `game_apps` when hosting only Blustone. Unlisted worlds use the primary application code. This example assigns world 7 to a hypothetical second title. Do not reuse a world ID when moving to a different title.
- The directory and returning player selection filter worlds by title. If the configured recommendation belongs to a different game, the first remaining world is recommended. PV checks the mapping again at login and derives the validation scope from the game certificate. Support for another game's native protocol, rules, assets or storefront requires separate work.
- With `transport_identities` configured, guest registration and login require a private header over mTLS from one listed adapter URI. Without it, legacy logins can issue OTPs without a transport association. A header from an unconfigured sender fails closed.

## How validation works

1. A fresh Transport exchange establishes a random family. The platform adapter forwards it over mTLS only for guest registration and account login.
2. PV authenticates the player and selects the world. The login transaction stores the encrypted OTP and expiry, advances the game login generation, and replaces the binding digests. Switching accounts on a transport removes the old account's authority to use that family. The previous account's OTP remains subject to its own login and revocation policy.
3. A world receives a separate opaque alias. Transport and PV compute it with HMAC-SHA-256 using the 32 family bytes over the ASCII label `blustone/session/v2`, one zero byte, then `world:` and the decimal registry ID. PV retains only hashes of the family and alias. Never put these values into access logs, user exports or game saves.
4. Authenticated renewal changes the token and key and preserves the family. A fresh exchange cannot inherit the player's association. A subsequent successful PV login establishes one. Supplying a valid OTP authorizes that operation alone.
5. The [private validator](game-server-validation.md) verifies the current game, world, player, expiry and account eligibility on each request. Only a missing OTP on the exact stock equipment promotion can use the alias. Game servers retain responsibility for inventory ownership, resources and operation-specific authorization.

## Upgrade and rollback

Back up both SQLite stores consistently. Upgrade the Transport session service first and authorize only the required binding scopes. Upgrade PV before Fixture World. Coordinate the platform adapter and PV identity settings, then enable the game host map and verify protected login on every adapter. Use a maintenance window if the processes cannot be switched together.

PV migrates live OTPs with their original expiry and selected world. Old rows have no transport binding until login. Pre-expiry credentials with an unknown lifetime remain invalid. Game membership survives sign-out and is included in the PV account export. Account deletion removes membership and session rows. Never run old and new writers against the same files. Restore compatible snapshots for a rollback and reconcile changes and erasures before reopening.

Check discovery, registration, login, a first-request equipment promotion, authenticated renewal, cold exchange, game switch and freeze. Confirm the validator advertises version 2 and that a nonparticipating or mismatched world receives no player data. Readiness cannot verify an upstream proxy's hostname rewrite or its certificate grants. Test those from the client side before admitting players.
