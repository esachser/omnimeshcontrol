# E20. Examples and reference architectures

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P1 | starts 0.4, complete 0.9 | M | new `omnimesh-examples` | E17 |

## Where it stands

YAML fragments in the README and a sample service in the configuration files. There is no application to run.

## Proposal: one application, many lessons

A small shop with services on different platforms, because the mixed environment is what sets Omnimesh apart:

| Service | Technology | Runs on |
| --- | --- | --- |
| `storefront` | Node.js | Kubernetes |
| `orders` | Go | Linux VM |
| `billing` | .NET on IIS, not modified | Windows Server |
| `stock` | Java, two versions | Linux VM |
| `database` | PostgreSQL over TCP | any |

| # | Example | Shows |
| --- | --- | --- |
| 1 | Two services on one machine | First contact |
| 2 | Windows and Linux | mTLS without code changes |
| 3 | Default deny | Opening only what is needed |
| 4 | HTTP rules | Read for all, write for one |
| 5 | Gradual release of `stock` v2 | Weighted split |
| 6 | Breaking things on purpose | Retries and circuit breaker |
| 7 | Legacy IIS application | Adopting the mesh in stages |
| 8 | Database protection | Policy for plain TCP |
| 9 | Kubernetes and VM | One mesh, two worlds |
| 10 | Two networks | Gateways |
| 11 | From a developer's Mac | Access without VPN |
| 12 | Observability | Metrics and traces in Grafana |

**Reference architectures**, each with diagram, sizing, failure behaviour and full configuration: one data centre, two data centres, hybrid with Kubernetes, regulated environment, offline network.

**Adoption guides**: from no mesh, from manual TLS, from a VPN.

## Tasks

- [ ] E20-1 Application and repository, under GPLv3 like the other repositories
- [ ] E20-2 Examples 1 to 4
- [ ] E20-3 Examples 5 to 8
- [ ] E20-4 Examples 9 to 12, with the matching evolutions
- [ ] E20-5 Automated labs: virtual machines, and kind for Kubernetes
- [ ] E20-6 All examples run in CI for each release
- [ ] E20-7 Five reference architectures
- [ ] E20-8 Adoption guides

## Done when

- Each example has a start, check and clean command, and passes in CI.
- Each resource and each policy field appears in at least one example.
