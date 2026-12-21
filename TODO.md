# Project follow-up work

These items record requested future work, not authorization to implement every
item immediately.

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
