# E04. Data plane identity and TLS hardening

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | 0.2 | M | omnimeshdp | E01 |

> Public version. Details of open security work are kept private until they are fixed.

## Where it stands

The agent asks SPIRE for the certificate of the calling process and opens an mTLS tunnel (HBONE, port 15008) in its name. The authorization engine uses compiled snapshots, evaluates deny rules first and denies by default, with 77% test coverage.

## Proposal

Harden identity handling and the TLS lifecycle, and make every failure mode explicit and tested.

## Tasks

- [ ] E04-1 TLS client lifecycle
- [ ] E04-2 Certificate cache lifecycle
- [ ] E04-3 Destination identity, with [E06](E06-agent-identity-and-stream.md)
- [ ] E04-4 Failure behaviour of TLS and SPIRE
- [ ] E04-5 Request destination handling
- [ ] E04-6 Define and document the meaning of a `DRY_RUN` policy
- [ ] E04-7 Readiness reflects interception
- [ ] E04-8 Negative tests for identity and headers

## Done when

- Every change has a test.
- Failures never reduce protection.
- Memory stays flat after one million short connections.
