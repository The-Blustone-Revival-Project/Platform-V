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

Then add `compose.export-signing.yaml` after the base, Natara and player overlays. It mounts the private key as a secret and sets `EXPORT_SIGNING_KEY_FILE`. Native deployments can set that variable directly. Exports require signing. If the variable is absent, export creation fails with HTTP 503 rather than producing unsigned data; other account operations can continue. A configured missing/invalid/wrong-type key fails startup. Restart after key changes. The Docker tool requires no external network while generating keys; Docker image builds use the existing build workflow.

## Creation and Natara delivery

Signing occurs when a new export snapshot is created. PV stores the signed package alongside the original export in its encrypted account database. Retrieving an old package never re-signs it with today's key. Request retention and account-deletion erasure apply equally to plain and signed copies. The notification queue's five-minute expiry does not apply to exports.

The normal owner-only, manage-scoped mTLS export route returns the stored signed package:

`GET /internal/natara/v1/players/me/requests/{request_id}/export`

The separate `/signed-export` route has been removed and returns 404. Chat must switch its download request to `/export`; response unwrapping and attachment delivery remain the same. The authenticated My Info download also always returns a signed package; legacy unsigned browser tickets are rejected with 410. There is no unsigned fallback.

The normal API envelope is `{ "data": { "protected":"...", "payload": { "account": { "pvid": 123 } }, "signature":"..." } }` (illustrative payload). The account data is plain, readable JSON, not an encoded string or encrypted document. Natara saves the **data object**, without the management envelope, as an attachment such as `pv-export.signed.json`. The reference natara-client adds its own HTTP wrapper; extract `body.data` there. Preserve the protected and signature strings. JSON indentation is harmless, including inside the payload; preserve payload field order, numeric literals and string escape spelling other than HTML escaping. Do not deserialize numbers through a lossy floating-point representation. The current Chat JSON attachment path preserves object order and integer precision; no Chat source change is required for ordinary export data.

An export created before signing was enabled has no signed package. The normal export endpoint returns 409 `export_signature_unavailable`; create a new export with signing configured. Old personal data is not retroactively signed. Wrong owners get 404 as with existing retrieval. A cleared/deleted export cannot still be retrieved through the export route.

The current public verification key is available at `GET /exports/signing-key` on the existing public player/web listener, not on transport's credential backend. It returns public PEM, or 404 when signing is disabled. Infrastructure must route that path to the player listener. This publishes only the current key; keep separately trusted public-key archives for previous keys. A key fetched alongside an untrusted package is not, by itself, proof that the key belongs to PV.

## Offline verification

```sh
go run ./cmd/export-sign verify \
  -in pv-export.signed.json \
  -public-key trusted-pv-export-public.pem \
  -issuer https://accounts.example \
  -out verified-export.json
```

Verification prints `valid:true` and signed metadata only after success, and exits nonzero on failure. The optional issuer flag checks the expected PV origin as well as the trusted key. The optional out file receives the normalized JSON export for new readable packages, or original bytes for historical encoded packages; an existing file is never overwritten. No data is imported and no account state is modified. Package inputs are bounded at 32 MiB; public-key input at 16 KiB. These commands can also be built as the `export-sign` executable or through Docker's existing `COMMAND=export-sign` build argument.

## Signature format and verification keys

New attachments use a PV-specific readable JSON signature format, not a standard flattened JWS serialization. `payload` is a JSON object, while `protected` and `signature` are Base64url-without-padding strings. Embedded profile images remain Base64 because they are binary image data. The protected header includes:

- `alg:Ed25519`, `typ:pv-export+json` and `export_schema:1`.
- `kid`, a `sha256:` fingerprint of the raw Ed25519 public key.
- `iss`, the configured PV public origin.
- `export_id` and `export_created_at`, identifying the original snapshot.

The signature covers ASCII `protected + "." + base64url(normalized_payload)`, binding metadata and data together. Normalize by removing insignificant JSON whitespace with Go `json.Compact`, then applying Go `json.HTMLEscape`; preserve key order, numeric literals and other string escape spellings. Verification uses the same normalization, so indentation does not invalidate the signature. This is deliberately not general semantic JSON canonicalization: sorting keys, changing number notation or rewriting arbitrary Unicode escapes may invalidate it. Algorithm, key ID and schema are pinned by the verifier; it does not fetch a key from an embedded URL or accept arbitrary algorithm choices. Duplicate/unknown package/header fields, altered bytes, wrong keys and mismatched expected issuers are rejected. Historical `typ:pv-export+jws` packages contain a Base64url string payload and remain supported by the verifier without re-signing or rewriting stored snapshots. They used flattened JWS signing input. New and historical formats retain the existing Ed25519 keys; this change does not replace the signing algorithm.

Rotate by generating a new pair, archiving the old public key/fingerprint, replacing the mounted private key and restarting PV. New exports use the new fingerprint; existing packages retain their original signature. Verification of old packages needs their original trusted public key, not an old private key. Never present a merely valid signature as proof that the snapshot is current, that its submitter owns the account, or that external game-server data is included. This remains a PV personal-data export, not a recovery contract.
