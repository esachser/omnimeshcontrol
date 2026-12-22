# E18. Enterprise security program

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | starts 0.2, complete 0.9 | L | all | E02, E04, E05, E06 |

Evolutions E02, E04, E05 and E06 fix known weaknesses. This one creates the process and the evidence that a company's security team asks for before it approves a component that runs in the kernel and handles identities.

## Where it stands

Good base: SPIFFE identities, short-lived certificates, default deny, and a driver device that only administrators and the system can open. Missing: threat model, security policy, signed releases, component inventory, external review. *[read]*

## Threat model: first draft

| Threat | Today | Evolution |
| --- | --- | --- |
| Someone on the network changes policy | **Possible**, the admin API is open | E05 |
| A compromised node announces another service | **Possible** | E06 |
| A compromised node keeps calling services after it cut the control plane | Prevented once an operator blocks the node with `omnimeshctl node block`: connected agents refuse it and close its connections at once. **Possible** until then, and towards agents that have no connection to the control plane. Steps in [RFC-0007](../../../rfcs/rfc-0007-node-identity-and-enrollment.md) | E04-12 (done) |
| A process uses another process's identity | Possible in edge cases | E04, E11 |
| A workload poses as the destination | Possible inside the trust domain | E04 |
| Traffic leaves unencrypted after a failure | Possible; several paths fail open | E02, E04 |
| An ordinary local user talks to the driver | Blocked by the device permissions | keep, and test |
| Stolen storage reveals secrets | No private keys found there, but topology and policies are | E09 |
| Someone installs a tampered binary | Not detectable, there are no signatures | here |

## Proposal

**Supply chain**
- Signed binaries, packages and images; an SBOM with each release; build provenance (SLSA); reproducible Go builds.
- Dependency and secret scanning in CI.

**Process**
- `SECURITY.md` with private reporting, response times and supported versions.
- A process for CVEs and security advisories.
- Required review for code that touches identity, TLS, policy or the kernel.

**Evidence**
- Published threat model.
- Fuzzing of the HTTP bridge, HBONE headers, protobuf and driver IOCTLs.
- Independent penetration test and driver review before 1.0.
- A hardening guide: ports, accounts, permissions, TLS, backup, logs.
- A mapping from Omnimesh controls to ISO 27001, SOC 2, PCI DSS and NIST SP 800-207. It helps customers with their own audits. It does **not** make Omnimesh certified.

**Cryptography**
- TLS 1.3 by default, and a documented list of algorithms.
- FIPS 140-3: Go has a native FIPS mode. Evaluate it and publish a position. Do not claim compliance without validation.

## Tasks

- [ ] E18-1 Threat model document, reviewed at each milestone
- [ ] E18-2 `SECURITY.md` in the three repositories
- [ ] E18-3 Signed releases, SBOM and provenance
- [ ] E18-4 Scanning in CI
- [ ] E18-5 Fuzzing targets, running continuously
- [ ] E18-6 Test the driver device permissions with an ordinary user
- [ ] E18-7 Hardening guide
- [ ] E18-8 FIPS position
- [ ] E18-9 Control mapping
- [ ] E18-10 External review and penetration test (**owner: needs a budget**)

## Done when

- No high or critical finding from the external review is open.
- Each release can be verified with public instructions.
- A security questionnaire can be answered by linking to published documents.
