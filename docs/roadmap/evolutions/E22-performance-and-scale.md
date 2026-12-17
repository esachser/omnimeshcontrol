# E22. Performance and scale

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P1 | baseline 0.2, targets 0.9 | M | all | E01, E04, E06 |

## Where it stands

I found no measurements. The README says "high-performance", which nobody can verify. The router and the policy engine use immutable snapshots with no locks, which is a good design.

## Known costs

From reading the code, not measured:

- One TLS connection per application connection ([E04](E04-dataplane-identity-and-tls.md)), probably the largest cost today.
- A search of all processes per connection on Linux ([E11](E11-linux-interception.md)).
- Each change goes to all agents ([E06](E06-agent-identity-and-stream.md)), and each snapshot makes separate storage reads per service and per route.
- The agent copies its whole policy state and recompiles it for each change.
- Log lines for each connection.

## Proposed targets

These are **starting proposals to discuss**, not predictions. Adjust them after the first baseline.

| Measure | Target for 1.0 |
| --- | --- |
| Added latency, HTTP on an open connection, p99 | under 1 ms per node |
| Throughput of one connection | over 70% of direct |
| Agent memory, 1,000 services | under 150 MB |
| Policy change reaches all agents, p99 | under 5 s |
| Size tested | 1,000 nodes, 2,000 services |
| Stability | 7 days under load with flat memory |

## Tasks

- [ ] E22-1 Repeatable benchmark: direct, proxy, proxy with mTLS, with HTTP processing
- [ ] E22-2 Baseline **before** the optimizations, published with its method
- [ ] E22-3 Agent simulator for the control plane
- [ ] E22-4 Scoped updates: each agent receives only what it can call
- [ ] E22-5 Group changes before recompiling
- [ ] E22-6 Batch the storage reads for snapshots
- [ ] E22-7 Regression alarm in CI
- [ ] E22-8 Seven day test
- [ ] E22-9 Sizing guide

## Done when

- Others can reproduce the published numbers with the repository's scripts.
- The limits that were tested are documented as the supported limits.
