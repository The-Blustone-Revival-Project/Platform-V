# Game server operator acceptance

PV requires acceptance of the current platform game server operator agreement
before a registered world can admit players. This is enforced by PV, not just a
Discord button: both the native catalog and registry-backed login routing
report an unaccepted world as unavailable. Game validation certificates are also
bound to the server and owner: mTLS establishment and every credential-validation
request require current acceptance. Probes still report actual health.

## Platform setup

Review and customize [the agreement](policies/OPERATOR-AGREEMENT.template.md).
The supplied version is a draft and must not be presented as an effective signed
agreement without operator review. The policy renderer produces a separate
`operator-agreement.html` page, with static locale pages and honest English
fallback labels. Host the approved document at an immutable HTTPS URL, retaining
each accepted edition. Calculate SHA-256 over the exact published HTML bytes.

A PV Owner reads `/internal/natara/v1/settings`, preserves the other settings,
and replaces its `operator_agreement` field using the normal full-settings PUT:

```json
{
  "url": "https://example.org/policies/operator-agreement-v1.html",
  "version": "1",
  "sha256": "<64 lowercase hexadecimal characters calculated from the published HTML>"
}
```

This object is the value of `settings.operator_agreement`, not the entire settings
request. A missing or null configuration blocks every registered world's online
eligibility. Full settings PUT now requires this field, including explicit null.
No database migration or automatic acceptance of existing records occurs.

PV does not download the document: the platform administrator is responsible for
matching its URL, version and digest to the published bytes. Publish a new URL,
version and digest for revisions; do not silently replace an accepted edition.
Any change to these three values invalidates existing acceptance immediately.

## Natara workflow

1. Use `GET /internal/natara/v1/operator-agreement` to retrieve
   `data.url`, `data.version`, `data.sha256` and the registry revision/ETag. This
   requires a verified `manage` or `catalog` mTLS identity; no actor or query.
2. Show the current owner the link, version, and a clear explicit acceptance
   action for the specific server. Do not infer acceptance from viewing the page,
   registration, a platform role or a prior owner's acceptance. Obtain the actor
   from the authenticated Discord interaction, never an editable argument.
3. On confirmation, send
   `PUT /internal/natara/v1/servers/{id}/operator-agreement` with:

   ```json
   {"version":"1","sha256":"<digest returned by PV>","accepted":true}
   ```

   Use the existing `X-Discord-User-ID`, `If-Match`, JSON content type and durable
   `Idempotency-Key` rules. Only the current owner may accept, including for a
   PV Owner's servers: a PV Owner cannot accept for someone else.
4. Preserve the exact mutation on uncertain retries. A 412 requires reloading
   state; if the agreement changed, show the new edition and obtain fresh consent.
   A 409 `operator_agreement_changed` also requires fresh review. A 503
   `operator_agreement_unavailable` means platform configuration is incomplete.
5. Read the server view: `operator_agreement_accepted` is the current eligibility
   decision. `server.agreement_acceptance` is the stored receipt, which may describe
   an older edition. Acceptance alone does not clear maintenance, failed health,
   disabled status or account restrictions. There is no platform-owner bypass.

Acceptance persists with the registry snapshot and includes owner, time and the
exact agreement descriptor. Mutation audit/idempotency follow existing registry
retention. Ownership transfer clears the receipt; account erasure removes it
with identifying server data. Owned-server exports already include this record.
The audit entry records the administrative action; it is not a digital signature
by the human or proof that they read every word.

Natara's bot UI must be implemented in its own project using this contract.
Do not expose these internal routes through public Transport. Deploying this
change requires an operator rollout: old worlds will appear offline until the
agreement is configured and each current owner explicitly accepts. The optional
startup-file routing mode has no server registry and cannot enforce this gate;
use registry-backed routing for partner worlds.

The operator-controlled `GAME_VALIDATOR_IDENTITIES_FILE` binds a certificate URI
to its server ID and owner ID. Natara cannot edit this file; see
[game credential provisioning](game-server-validation.md). The agreement gate
does not grant access automatically: a platform administrator must still approve
and provision the certificate, its minimal scope and binding. Missing bindings
fail closed. Existing game integrations must provision this file before upgrade.

The agreement establishes data-handling conditions. It does not by itself create
any legally required international-transfer mechanism or resolve the legal role
of each independent operator.
