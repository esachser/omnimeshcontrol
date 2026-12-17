# E18. Enterprise security program

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | starts 0.2, complete 0.9 | L | all | E02, E04, E05, E06 |

> Public version. Details of open security work are kept private until they are fixed.

## Where it stands

Good base: SPIFFE identities, short-lived certificates and deny by default. Still to come: a published threat model, a security policy, signed releases, a component inventory and an external review.

## Proposal

**Supply chain**: signed binaries and images, an SBOM and build provenance for each release. **Process**: private reporting, response times, advisories. **Evidence**: threat model, fuzzing, external review, hardening guide, and a mapping to ISO 27001, SOC 2, PCI DSS and NIST SP 800-207, which helps audits but is not a certification. **Cryptography**: TLS 1.3 by default and a published FIPS 140-3 position.

## Tasks

- [ ] E18-1 Threat model, reviewed at each milestone
- [ ] E18-2 `SECURITY.md` in the three repositories
- [ ] E18-3 Signed releases, SBOM and provenance
- [ ] E18-4 Scanning in CI
- [ ] E18-5 Fuzzing targets
- [ ] E18-6 Driver access tests
- [ ] E18-7 Hardening guide
- [ ] E18-8 FIPS position
- [ ] E18-9 Control mapping
- [ ] E18-10 External review and penetration test

## Done when

- No high or critical finding from the external review is open.
- Each release can be verified with public instructions.
