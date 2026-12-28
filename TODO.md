# Project follow-up work

These items record requested future work, not authorization to implement every
item immediately.

- [ ] Reserve both square brackets (`[` and `]`) anywhere in a player-chosen
  nickname, including a single unmatched bracket. Cover new names and renames,
  preserve existing names and authorized staff naming, and update the policy
  tests, documentation and Natara's guidance.

- [ ] Revisit and rework digitally signed player exports with the operator.
  Agree the requirements before changing the implementation. Review issuer trust,
  independently operated services, long-term public-key availability and key
  rotation, and how future game-server exports would retain their provenance.
  Current signing attests origin and integrity only; import/restoration is not
  implemented or guaranteed. See [the current implementation](docs/signed-exports.md).
- [ ] Design authenticated cooperation with game servers for combined PV/game
  exports. This is a future goal; current exports cover PV-held data only.
- [ ] Complete the reusable Terms of Service and Privacy Policy templates through
  operator discussion. See [policy decisions and open items](docs/policy-planning.md).

- [ ] Resolve the [player privacy audit](docs/policy-audit.md) publication blockers before issuing policies: feedback attribution, implicit collection, active deletion, scene transcript retention, and coverage of Chat data in privacy requests.
- [ ] Design deletion reconciliation after backup restores; verify in an isolated restore before reopening services.
- [ ] Choose explicit audit/aggregate/assistant retention and make expiry independent of future user activity.
- [ ] Establish a private privacy-request contact and fallback outside Discord; decide children/report handling, correction and appeals.
- [ ] Confirm AI provider retention/region settings and distinguish Application Insights retention from Loki.

- [ ] Deploy and verify the new registry administrative-audit retention (default 365 days); the source implementation is complete, but production behavior has not changed.

- [x] Implement the [shared service-message queue](docs/service-message-queue.md), preserving notice compatibility and separating Chat Discord IDs from game-service PVIDs. Chat/game consumers and deployment remain separate tasks.

- [ ] Deploy and configure service-message subscriptions only after corresponding
  Chat/game erasure consumers are implemented and tested. PV queue implementation
  is complete; see docs/service-message-queue.md and docs/chat-erasure-handoff.md.
- [ ] Implement the separate off-VM deletion journal in backup Blob storage and
  validate restore reconciliation; the new queue does not replace this safeguard.

- [ ] Verify the operator-reported Outlook 1 Year Delete assignment covers the
  intended support store; review group/subscriber copies and temporary recovery.
  The screenshot confirms an available policy, not its complete assignment scope.
- [ ] Have the Chat/Natara implementation follow docs/support-mailbox.md for export
  scope and directing correspondence requests to the published support contact.
- [ ] Update deployed support links to support@vshower.com only in a separately
  authorized deployment; this documentation change does not change production.
