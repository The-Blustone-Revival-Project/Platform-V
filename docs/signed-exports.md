# Signed player exports

Requested follow-up: the operator wants to revisit the signing design before
settling long-term use across independently operated services. Combined PV/game
exports are a future goal; current scope remains PV-only. See the
[project TODO](../TODO.md) and [policy drafting notes](policy-planning.md).

PV can attest that it issued an export and that its bytes have not changed. This feature provides authenticity only: it adds no import endpoint, recovery workflow, proof of current account ownership or promise that an export is a restorable backup.

## Enable signing

Generate a dedicated export key, separate from the database encryption key, TLS identities and Discord credentials. The tool refuses to overwrite existing files:

```sh
go run ./cmd/export-sign keygen \
  -private-key .secrets/export-signing.pem \
  -public-key .secrets/export-signing-public.pem
```

Private keys are PKCS8 PEM; public keys are SubjectPublicKeyInfo PEM. Protect the private file with the same secret-management boundary as other service secrets and back it up separately from the database. Do not commit or give it to Natara. Publish/archive the public key and fingerprint through a trusted channel.

For Docker, generate the files with service ownership:

```sh
docker compose -f compose.yaml -f compose.export-signing.yaml --profile tools \
  run --build --rm export-tools keygen \
  -private-key /keys/export-signing.pem \
  -public-key /keys/export-signing-public.pem -owner 65532
```

Then add `compose.export-signing.yaml` after the base, Natara and player overlays. It mounts the private key as a secret and sets `EXPORT_SIGNING_KEY_FILE`. Native deployments can set that variable directly. Signing is disabled when the variable is absent; a configured missing/invalid/wrong-type key fails startup rather than silently producing unsigned new exports. Restart after key changes. The Docker tool requires no external network while generating keys; Docker image builds use the existing build workflow.

## Creation and Natara delivery

Signing occurs when a new export snapshot is created. PV stores the signed package alongside the original export in its encrypted account database. Retrieving an old package never re-signs it with today's key. Request retention and account-deletion erasure apply equally to plain and signed copies. The notification queue's five-minute expiry does not apply to exports.

The existing route still returns ordinary JSON:

`GET /internal/natara/v1/players/me/requests/{request_id}/export`

The new owner-only, manage-scoped mTLS route returns the stored signed package:

`GET /internal/natara/v1/players/me/requests/{request_id}/signed-export`

The normal API envelope is `{ "data": { "protected":"...", "payload":"...", "signature":"..." } }`. Natara saves the **data object**, without the management envelope, as an attachment such as `pv-export.signed.json`. The reference natara-client adds its own HTTP wrapper; extract `body.data` there. Do not decode/reformat/re-encode the payload or protected fields. Reformatting only the outer three-field package JSON is harmless.

An export created before signing was enabled has no signed package. The new endpoint returns 409 `signed_export_unavailable`; request a new export if attestation is wanted. Old personal data is not retroactively signed. Wrong owners get 404 as with existing retrieval. A cleared/deleted export cannot still be retrieved through the signed route.

The current public verification key is available at `GET /exports/signing-key` on the existing public player/web listener, not on transport's credential backend. It returns public PEM, or 404 when signing is disabled. Infrastructure must route that path to the player listener. This publishes only the current key; keep separately trusted public-key archives for previous keys. A key fetched alongside an untrusted package is not, by itself, proof that the key belongs to PV.

## Offline verification

```sh
go run ./cmd/export-sign verify \
  -in pv-export.signed.json \
  -public-key trusted-pv-export-public.pem \
  -issuer https://accounts.example \
  -out verified-export.json
```

Verification prints `valid:true` and signed metadata only after success, and exits nonzero on failure. The optional issuer flag checks the expected PV origin as well as the trusted key. The optional out file receives the original export bytes exactly; an existing file is never overwritten. No data is imported and no account state is modified. Package inputs are bounded at 32 MiB; public-key input at 16 KiB. These commands can also be built as the `export-sign` executable or through Docker's existing `COMMAND=export-sign` build argument.

## Signature format and verification keys

The attachment is a flattened JSON Web Signature with three Base64url-without-padding strings. Payload contains the exact JSON snapshot, including profile-photo Base64 where present. Its protected header includes:

- `alg:Ed25519`, `typ:pv-export+jws` and `export_schema:1`.
- `kid`, a `sha256:` fingerprint of the raw Ed25519 public key.
- `iss`, the configured PV public origin.
- `export_id` and `export_created_at`, identifying the original snapshot.

The signature covers ASCII `protected + "." + payload`, binding metadata and data together. Algorithm, key ID and schema are pinned by the verifier; it does not fetch a key from an embedded URL or accept arbitrary algorithm choices. Duplicate/unknown package/header fields, altered bytes, wrong keys and mismatched expected issuers are rejected. The standard format follows [JWS (RFC 7515)](https://www.rfc-editor.org/rfc/rfc7515) and the fully specified [Ed25519 algorithm identifier (RFC 9864)](https://www.rfc-editor.org/rfc/rfc9864.html).

Rotate by generating a new pair, archiving the old public key/fingerprint, replacing the mounted private key and restarting PV. New exports use the new fingerprint; existing packages retain their original signature. Verification of old packages needs their original trusted public key, not an old private key. Never present a merely valid signature as proof that the snapshot is current, that its submitter owns the account, or that external game-server data is included. This remains a PV personal-data export, not a recovery contract.
