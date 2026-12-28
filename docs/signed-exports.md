# Signed player exports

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

## Reading the ZIP

Extract the whole archive into a new directory. Open `Index.html` offline for
a profile, activity summary, world visits, service results and links to the
records. The page has no scripts or remote resources. The ZIP is private
and unencrypted. Keep it somewhere safe, including any extracted copies.

- `README.txt` explains the scope, generation time and any missing contributions.
- `Platform/` holds account details, statistics, preferences, social data,
  mail, notices, requests, owned worlds and available PNG portraits.
- `Natara/` separates feedback from authored prompts. `GameChat/` separates
  messages and statistics. Additional chat sources get numbered folders.
- `Worlds/<server_id>/Export.json` preserves a participating world's fields.
  All file names are chosen by PV. Missing services have a status in the
  manifest and no invented data. Unrecognized fields remain in the export.

The Discord workflow uses best-effort collection. Contributions remain JSON,
with the existing 2 MiB upload and 4 MiB combined contribution limits. My Info
still creates immediate platform-only snapshots. Both flows require signing.

## Delivery

PV builds and signs the archive once. The private owner-only GET on
`/internal/natara/v1/players/me/requests/{id}/export` returns 202 while pending.
On completion the JSON bridge carries `data.format` (blustone-zip-v2),
`data.complete` and `data.archive_base64`. Decode once and send the exact
ZIP bytes privately. The wrapper's completeness hint is for display. The
signed manifest is authoritative. The updated bridge allows 44 MiB only for
export responses to accommodate base64. Update PV, the bridge, static assets
and bot together. Older signed JSON files can still be verified offline.
Request a new export for a pre-upgrade download or expired browser ticket.

Natara checks the interaction's file limit. If the ZIP exceeds it, or Discord
rejects the size, the DM gives the owner their request ID. In My Info, use
**Retrieve Discord export** within 24 hours of the request, subject to earlier
request cleanup. PV checks the authenticated player, CSRF token, current
Discord association and completed request. This issues a fresh five-minute
single-use link to the same archive. The request ID alone cannot download it.
Never log these values or post them in public channels.

An export created before signing was enabled has no signed package. The normal export endpoint returns 409 `export_signature_unavailable`; create a new export with signing configured. Old personal data is not retroactively signed. Wrong owners get 404 as with existing retrieval. A cleared/deleted export cannot still be retrieved through the export route.

The current public verification key is available at `GET /exports/signing-key` on the existing public player/web listener, not on transport's credential backend. It returns public PEM, or 404 when signing is disabled. Infrastructure must route that path to the player listener. This publishes only the current key; keep separately trusted public-key archives for previous keys. A key fetched alongside an untrusted package is not, by itself, proof that the key belongs to PV.

## Offline verification

Run this before opening files from an untrusted source. Use an independently
trusted key for the issuer. Keep old keys for exports issued before rotation.

```sh
go run ./cmd/export-sign verify -in Blustone-Export.zip -public-key trusted.pem -issuer https://accounts.example -out verified-manifest.json
```

Version 2 signs the exact bytes of `manifest.json` with Ed25519. The raw
64-byte signature is in `manifest.sig`. The manifest records the issuer,
key ID, schema, request ID, creation and completion times, scope, service
statuses, history coverage, and the byte count and SHA-256 of each other
file, including the offline report. Recompression can change ZIP metadata
without changing these files. The verifier never extracts paths. It checks
the signature, expected issuer when supplied, exact member set, sizes and
hashes. It rejects duplicate names, unsafe paths, changed or missing content
and unexpected files. Preserve relative file names and contents if repacking.

Limits are 32 MiB compressed, 64 MiB expanded, 2,048 members, 1 MiB for the
manifest and 16 KiB for public PEM. A nonzero exit means verification failed.
The optional output saves the authenticated manifest for ZIP or verified
payload for legacy JSON, without overwriting existing files. No data is imported.
