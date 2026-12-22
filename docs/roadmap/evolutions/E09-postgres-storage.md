# E09. PostgreSQL storage for the control plane

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P1 | 0.3 | L | omnimeshcontrol | E07, E08 |

## Why

Many companies already run PostgreSQL with backup, monitoring, encryption and a support team. Few want to run etcd outside Kubernetes. A managed PostgreSQL also removes the hardest part of operating the control plane.

## Where it stands

The hexagonal design helps: storage is behind ports (`ResourceStore`, `StateStore`, `TrafficPolicyStore`, `EndpointHealthStore`, `DependencyStore`, `DNSRecordManager`, `NodeTracker`). But the ports expose etcd ideas, and `main.go` is wired to etcd only.

| etcd feature in use | PostgreSQL equivalent |
| --- | --- |
| Lease (`leaseID int64` in the ports) | `node_sessions` table with `expires_at`, renewed in batches, plus a cleaner run by the leader |
| Watch | `changes` table with a growing sequence, written in the same transaction. `LISTEN/NOTIFY` only wakes the readers, who then read the table. Polling covers lost notifications |
| Compare and swap | Transactions and a version column |
| Leader election | Session advisory lock |
| Address counter and free list | `UNIQUE (address)` constraint |
| SkyDNS keys read by CoreDNS | **No equivalent.** See below |

**Sequence trap:** rows can commit out of sequence order, so a reader that only remembers the last number may skip one. The change feed has to handle this, for example by taking a lock while assigning numbers, or by reading only below the oldest open transaction.

## DNS is the hidden part

CoreDNS reads names straight from etcd. Without etcd, names need another path.

**Direction (Eduardo, 2026-12-22): the control plane answers mesh DNS itself**, with an existing DNS library. Consul does the same: its servers have a [DNS interface](https://developer.hashicorp.com/consul/docs/services/discovery/dns-forwarding), and the company's DNS servers forward only the `.consul` names to it.

- One implementation works for both storages, and there is nothing extra to install. CoreDNS and the SkyDNS keys are no longer needed, with etcd either.
- It answers only the mesh zone (`OMNIMESH_DNS_ZONE`). The company's DNS servers forward that zone to it. It does not resolve other names.
- Names stop resolving when no control plane instance is up. The control plane must be highly available anyway (E07), so every instance answers, not only the leader.
- Library: [miekg/dns](https://codeberg.org/miekg/dns), which CoreDNS is built on. New work goes into version 2, so start with that one if it is stable enough by then.

To settle in the design:

- **DNS as its own process**: an optional way to run the same DNS server apart from the control plane. Eduardo suggested it. Open: where that process gets the names from, and if it keeps answering while the control plane is down.

Possible later: the **agent answers mesh DNS locally**, from the configuration it already has, as Istio does with its [DNS proxy](https://istio.io/latest/docs/ops/configuration/traffic-management/dns-proxy/). Names then also resolve on the nodes while the whole control plane is down.

Alternatives, not chosen:

| Alternative | Why not |
| --- | --- |
| CoreDNS plugin that asks the control plane | CoreDNS stays as a component to run. External plugins are compiled in, so we would ship our own CoreDNS build |
| CoreDNS plugin that reads PostgreSQL | Needs our own CoreDNS build too, and access to the database. Our tables become a contract with the plugin, and etcd needs another path. The existing plugin [pdsql](https://coredns.io/explugins/pdsql/) expects the tables of PowerDNS. In its favour: names resolve while the control plane is down |

## Proposal

1. Clean the ports first: a `Session` in place of `leaseID`, an opaque `Revision`, and watch events that include "start again from a list".
2. Write one conformance test suite, and make etcd pass it.
3. Implement PostgreSQL against the same suite.
4. Select with `OMNIMESH_STORAGE=etcd|postgres`.

Support both in 1.0. Recommended default: PostgreSQL for new installations outside Kubernetes. *(my opinion; owner to confirm)*

## Tasks

- [ ] E09-1 RFC: storage contract, schema, change feed, supported versions
- [ ] E09-2 Remove etcd ideas from the ports
- [ ] E09-3 Conformance suite, passing on etcd
- [ ] E09-4 Schema and versioned migrations, with a rollback policy
- [ ] E09-5 Resource, state, policy, health and dependency stores
- [ ] E09-6 Sessions, cleaner and leader election
- [ ] E09-7 Change feed, tested with concurrent writers and broken connections
- [ ] E09-8 DNS without etcd: the control plane answers the mesh zone itself, see above. Start with an RFC that also settles whether DNS can run as its own process
- [ ] E09-9 TLS, least-privilege roles and password rotation
- [ ] E09-10 Export and import between storages
- [ ] E09-11 Load and failover tests (change of primary, connection pooler)

Note: `LISTEN/NOTIFY` and session advisory locks do not work through a pooler in transaction mode. Those connections must go direct, and the documentation must say so.

## Done when

- The same conformance and end-to-end tests pass on both storages.
- A PostgreSQL failover causes no lost change and no data plane interruption.
- A mesh moves from etcd to PostgreSQL with the documented procedure and keeps all its addresses.
