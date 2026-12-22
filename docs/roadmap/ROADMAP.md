# Omnimesh: roadmap to 1.0.0

Based on the code as of 2026-12-15: OmnimeshCallout `4521268`, omnimeshcontrol `e895ff0`, omnimeshdp `d6e8832`.

## Summary

**Omnimesh is an advanced prototype with a good architecture.** The main path exists on Windows and Linux: capture a connection, identify the process, open an mTLS tunnel in its name, route it and authorize it. Configuration, addresses, DNS, identities, metrics and traces are there too.

**It is not ready for production, and the reason is not missing features.** Four things have to come first:

1. The driver has faults that can crash Windows ([E02](evolutions/E02-windows-driver-stability.md)).
2. Anyone who reaches the admin port can change the whole mesh. By default, only the local machine can reach it ([E05](evolutions/E05-control-plane-access-security.md)).
3. Identity is not checked in several places, so a node can pose as another ([E04](evolutions/E04-dataplane-identity-and-tls.md), [E06](evolutions/E06-agent-identity-and-stream.md)).
4. Two namespaces with default settings gave out the same addresses: fixed for new namespaces ([E08](evolutions/E08-ipam-and-resource-consistency.md)).

So the order is: **make it solid, make it secure, make it durable, make it installable, and then expand** to Kubernetes and macOS. Adding platforms first would multiply the same faults.

## What 1.0.0 means

A company can install Omnimesh from signed packages on Windows Server and Linux, connect a Kubernetes cluster and developer Macs, choose etcd or PostgreSQL, and operate it with the published documentation. Failures never turn off encryption or policy silently. The API stays compatible.

| Platform | 1.0.0 |
| --- | --- |
| Windows Server 2022, 2025 and Windows 11, x64 | Supported |
| Linux, x64 and arm64 | Supported |
| Kubernetes, Linux nodes | Supported |
| Kubernetes, Windows nodes | Preview |
| macOS, outbound | Supported |
| Windows arm64, macOS inbound | Preview |
| IPv6, UDP, federation, global rate limit, z/OS | After 1.0 |

## How to read the evidence

Each evolution file marks its findings:

- *[ran]*: I executed it and saw the result.
- *[read]*: I concluded it from the code, without reproducing it.
- *[guess]*: not verified.

What I ran: build, vet and tests of both Go projects, cross-compilation for Linux and macOS, coverage, and an attempt to build the driver. I did not run the mesh, load the driver, or run the race detector. **The first task for each finding is a test that reproduces it.**

## Current state

| Area | State | Comment |
| --- | --- | --- |
| Architecture | Good | Clear separation (hexagonal) in both Go projects |
| Tests | Fair | All that ran pass. Storage, gRPC client and WFP have little or none. CI in the two Go repositories |
| Windows capture | Prototype | Works by design, with stability faults. Not signed. WinDivert as alternative |
| Linux capture | Good base | nftables and iptables. Expensive process lookup |
| Control plane on Linux | Compiles | Not yet run there as a whole |
| macOS | Compiles only | Data plane without capture |
| Kubernetes | Not started | |
| mTLS and identity | Working, with gaps | SPIFFE and SPIRE integrated |
| Authorization | Good | TCP and HTTP rules, default deny |
| Balancing, split, retries | Working | Weights ignored; retry names aligned (E10-1) |
| Circuit breaker, rate limit, outlier detection | **Accepted but not applied** | Configuration has no effect |
| Storage | etcd only | Ports prepared, but with etcd ideas in them |
| High availability | Incomplete | No leader is ever elected; watches can stop silently |
| Observability | Good | Dashboards and diagnosis tools missing |
| Installation, releases | Not started | No versions or packages |
| Enterprise documentation, examples | Not started | Good technical texts, some out of date |
| License | **Changing** | Decided 2026-12-18: AGPLv3 or later, with a CLA and a registered trademark. The repositories still carry GPLv3 or later (from 2026-12-16) until E21-12 is done |

## Priorities

- **P0**: without it there is no safe 1.0.
- **P1**: part of the promise of 1.0.
- **P2**: partly in 1.0.
- **P3**: after 1.0.

Size compares the evolutions with each other (M, L, XL). It is my estimate, not a deadline. I give no dates because I do not know how many people will work on it.

| ID | Evolution | Priority | Size | Milestone | Depends on |
| --- | --- | --- | --- | --- | --- |
| [E01](evolutions/E01-build-ci-and-tests.md) | Build, CI and tests | P0 | M | 0.1 | |
| [E02](evolutions/E02-windows-driver-stability.md) | Windows driver stability | P0 | M | 0.1 | |
| [E03](evolutions/E03-driver-build-signing-install.md) | Driver build and signing | P0 | L | 0.1, 0.4 | E02 |
| [E04](evolutions/E04-dataplane-identity-and-tls.md) | Data plane identity and TLS | P0 | M | 0.2 | E01 |
| [E05](evolutions/E05-control-plane-access-security.md) | Control plane access security | P0 | M | 0.2 | E01 |
| [E06](evolutions/E06-agent-identity-and-stream.md) | Agent identity and stream | P0 | M | 0.2 | E01 |
| [E07](evolutions/E07-control-plane-reliability-and-ha.md) | Reliability and high availability | P1 | L | 0.3 | E01, E06 |
| [E08](evolutions/E08-ipam-and-resource-consistency.md) | Addresses and consistency | P0 | M | 0.1, 0.3 | E01 |
| [E09](evolutions/E09-postgres-storage.md) | **PostgreSQL storage** | P1 | L | 0.3 | E07, E08 |
| [E10](evolutions/E10-traffic-policy-enforcement.md) | Traffic policy enforcement | P1 | L | 0.4 | E04, E06 |
| [E11](evolutions/E11-linux-interception.md) | Linux capture and parity | P1 | M | 0.4 | E01, E04 |
| [E12](evolutions/E12-kubernetes.md) | **Kubernetes** | P1 | XL | 0.5 | E04, E06, E07, E11 |
| [E13](evolutions/E13-macos.md) | **macOS** | P1 | L | 0.6 | E01, E04 |
| [E14](evolutions/E14-gateways-and-multi-network.md) | Gateways and networks | P1 | L | 0.5 | E04, E06 |
| [E15](evolutions/E15-ipv6-and-udp.md) | IPv6 and UDP | P2 | L | 0.9, after 1.0 | E02, E08 |
| [E16](evolutions/E16-observability-and-operations.md) | Observability and operation | P1 | M | 0.4 | E06 |
| [E17](evolutions/E17-installation-and-upgrades.md) | **Installation and upgrades** | P0 | L | 0.4 | E01, E03, E05 |
| [E18](evolutions/E18-enterprise-security.md) | **Enterprise security program** | P0 | L | 0.2 to 0.9 | E02, E04, E05, E06 |
| [E19](evolutions/E19-documentation.md) | **Enterprise documentation** | P0 | L | 0.1 to 0.9 | all |
| [E20](evolutions/E20-examples.md) | **Examples and architectures** | P1 | M | 0.4 to 0.9 | E17 |
| [E21](evolutions/E21-releases-api-and-licensing.md) | Releases, API, license, support | P0, P1 | M | 0.1, 0.9 | E01 |
| [E22](evolutions/E22-performance-and-scale.md) | Performance and scale | P1 | M | 0.2, 0.9 | E01, E04, E06 |
| [E23](evolutions/E23-zos-exploration.md) | z/OS (mainframe) | P3 | exploration | after 1.0 | 1.0.0, E14 |

## Milestones

```mermaid
flowchart LR
  M1["0.1<br/>Solid ground"] --> M2["0.2<br/>Secure by default"] --> M3["0.3<br/>Durable"]
  M3 --> M4["0.4<br/>Installable"] --> M5["0.5<br/>Kubernetes"]
  M2 --> M6["0.6<br/>macOS"]
  M5 --> M9["0.9<br/>Release candidate"]
  M6 --> M9 --> V1["1.0.0"] --> Z["z/OS, IPv6, UDP,<br/>federation"]
```

macOS depends only on 0.2, so a second person could start it early.

### 0.1 Solid ground

Scope: E01, E02, E03 (build), E08 (duplicate addresses), E21 (license), E19 (correct wrong documents).

- [ ] The three projects build from a fresh clone, and the control plane also on Linux
- [ ] CI is required on every change, with real storage and the end-to-end lab
- [ ] The driver runs 24 hours under Driver Verifier without a fault
- [ ] Two namespaces never share an address
- [x] License decided: AGPLv3 or later, with a CLA (2026-12-18)
- [ ] AGPLv3 text and headers in all repositories, and the CLA required before the first external contribution
- [ ] Signing process started with Microsoft, and with Apple

### 0.2 Secure by default

Scope: E04, E05, E06, E18 (threat model), E22 (baseline).

- [ ] A default installation refuses anonymous administration
- [ ] A node cannot pose as another node or service
- [ ] No failure leads to clear text traffic
- [ ] Threat model published
- [ ] First performance numbers published

### 0.3 Durable

Scope: E07, E08, E09.

- [ ] Any control plane instance can stop without effect on traffic
- [ ] The same tests pass on etcd and PostgreSQL
- [ ] Backup and restore practised

### 0.4 Installable

Scope: E03 (signing), E10, E11, E16, E17, E19 (installation and operation), E20 (examples 1 to 8).

- [ ] Signed packages for Windows and Linux; upgrade and rollback tested
- [ ] Every accepted policy has an effect, or is rejected
- [ ] A new user reaches two services with mTLS in 15 minutes
- [ ] **First pilot with an external user**

### 0.5 Kubernetes

Scope: E12, E14, E20 (examples 9 and 10).

- [ ] Installation by Helm
- [ ] Pod and Windows server call each other, with policy
- [ ] Two networks joined by gateways

### 0.6 macOS

Scope: E13, E20 (example 11).

- [ ] Signed and notarized package
- [ ] A developer reaches a mesh service with their own identity

### 0.9 Release candidate

Scope: E15 (safe behaviour), E18 (external review), E19, E20, E21, E22.

- [ ] API frozen as `v1`
- [ ] External security review with no high finding open
- [ ] Complete documentation, tested by people new to the project
- [ ] Tested limits published
- [ ] Two pilots running, 30 days without a serious fault

### 1.0.0

- [ ] All exit criteria above met, with evidence linked
- [ ] No P0 task open
- [ ] Upgrade from 0.9 tested
- [ ] Support and security contacts active

## How to follow progress

This file is the tracker. The rules are simple:

1. Each task has an id, for example `E05-1`. Use it in the branch name and in the commit or pull request.
2. The same change that completes a task marks its box in the evolution file.
3. An evolution is **done** when its "Done when" list is demonstrated, not when its boxes are marked.
4. Update the table below once a week. `Evidence` links to the test, release or document that proves it.
5. A milestone closes with a short review: what slipped, what we learned, what changes in the order.
6. New findings become a task in an evolution, or a new `Enn` file. Nothing stays only in a conversation.

This command counts the tasks, from the root of this repository:

```powershell
Get-ChildItem docs/roadmap/evolutions/*.md | ForEach-Object { $t = Get-Content $_; [pscustomobject]@{ Evolution = $_.BaseName; Done = @($t -match '^- \[x\]').Count; Total = @($t -match '^- \[[ x]\]').Count } } | Format-Table
```

Status values: `not started`, `in progress`, `blocked`, `done`.

| ID | Status | Done / total | Owner | Evidence or obstacle | Updated |
| --- | --- | --- | --- | --- | --- |
| [E01](evolutions/E01-build-ci-and-tests.md) | in progress | 3 / 9 | | `.github/workflows/ci.yml` in both Go repositories; macOS amd64 and Windows arm64 are only compiled | 2026-12-16 |
| [E02](evolutions/E02-windows-driver-stability.md) | in progress | 3 / 10 | | Ordered teardown and safe filter context, tested under load in a virtual machine with Driver Verifier on | 2026-12-17 |
| [E03](evolutions/E03-driver-build-signing-install.md) | not started | 0 / 8 | | | 2026-12-16 |
| [E04](evolutions/E04-dataplane-identity-and-tls.md) | in progress | 13 / 14 | | Identities cannot mix, the agent stops rather than run without mTLS or capture, dials only its registered services, any policy can be tested in dry run, bad certificates are proven to be refused, only a node running the destination service can complete the handshake, a new tunnel needs valid certificates on both sides, a calling node must prove which node it is, and an operator can block a node, which ends its connections at once | 2026-12-22 |
| [E05](evolutions/E05-control-plane-access-security.md) | in progress | 2 / 9 | | Admin API only on the local machine by default; startup refuses addresses that would drop the agents' mTLS | 2026-12-17 |
| [E06](evolutions/E06-agent-identity-and-stream.md) | in progress | 8 / 9 | | agents start with a saved configuration while the control plane is down (`omnimeshdp` `orchestrator/offline_start_test.go`); `omnimeshdp` `agent/health_cache_test.go`; one queue per agent stream and safe reconnects (`grpcadapter/agent_stream_test.go`); agents confirm numbered messages (`grpcadapter/config_status_test.go`); route changes announced in one order (`etcdstore/route_order_test.go`); agents must present their node's SPIFFE ID (RFC-0007); each announced service is proven with its own JWT-SVID, tested with real SPIRE; SPIRE selector kinds checked | 2026-12-21 |
| [E07](evolutions/E07-control-plane-reliability-and-ha.md) | not started | 0 / 8 | | | 2026-12-16 |
| [E08](evolutions/E08-ipam-and-resource-consistency.md) | in progress | 2 / 8 | | `etcdstore/address_uniqueness_test.go`, run against real etcd | 2026-12-16 |
| [E09](evolutions/E09-postgres-storage.md) | not started | 0 / 11 | | | 2026-12-16 |
| [E10](evolutions/E10-traffic-policy-enforcement.md) | in progress | 1 / 10 | | `retry_contract_test.go` in both Go repositories | 2026-12-16 |
| [E11](evolutions/E11-linux-interception.md) | not started | 0 / 7 | | | 2026-12-16 |
| [E12](evolutions/E12-kubernetes.md) | not started | 0 / 13 | | | 2026-12-16 |
| [E13](evolutions/E13-macos.md) | not started | 0 / 8 | | | 2026-12-16 |
| [E14](evolutions/E14-gateways-and-multi-network.md) | not started | 0 / 7 | | | 2026-12-16 |
| [E15](evolutions/E15-ipv6-and-udp.md) | not started | 0 / 6 | | | 2026-12-16 |
| [E16](evolutions/E16-observability-and-operations.md) | not started | 0 / 10 | | | 2026-12-20 |
| [E17](evolutions/E17-installation-and-upgrades.md) | not started | 0 / 10 | | | 2026-12-16 |
| [E18](evolutions/E18-enterprise-security.md) | not started | 0 / 10 | | | 2026-12-16 |
| [E19](evolutions/E19-documentation.md) | not started | 0 / 10 | | | 2026-12-16 |
| [E20](evolutions/E20-examples.md) | not started | 0 / 8 | | | 2026-12-16 |
| [E21](evolutions/E21-releases-api-and-licensing.md) | in progress | 2 / 15 | | License changed to AGPLv3 or later with a CLA (2026-12-18); repositories still on GPLv3 until E21-12 | 2026-12-20 |
| [E22](evolutions/E22-performance-and-scale.md) | not started | 0 / 9 | | | 2026-12-16 |
| [E23](evolutions/E23-zos-exploration.md) | not started | 0 / 4 | | | 2026-12-16 |

If more people join, the same ids can become issues, with one GitHub milestone for each version. I created nothing on GitHub.

## Decisions needed from the owner

| # | Decision | Recommendation | Needed by |
| --- | --- | --- | --- |
| 1 | License | **Decided 2026-12-18: AGPLv3 or later everywhere, a CLA from the first external contribution, and the Omnimesh trademark registered.** Replaces GPLv3 (2026-12-16). Goal: nobody sells a closed fork or offers Omnimesh as a service without sharing changes, and the owner can still relicense (Apache 2.0, dual or commercial) | done |
| 2 | Legal entity for the Microsoft and Apple accounts | Start now; it depends on third parties | 0.1 |
| 3 | Does a `DRY_RUN` policy allow traffic? | **Decided 2026-12-18: no, it only logs.** Dry run becomes a flag on any policy (E04-9) | done |
| 4 | Default storage | PostgreSQL outside Kubernetes, support both | 0.3 |
| 5 | Meaning of the SPIFFE ID in Kubernetes | Service account | 0.5 |
| 6 | Identity source on macOS | Decide after a prototype | 0.6 |
| 7 | Budget for an external security review | Reserve it before 0.9 | 0.5 |

## Main risks

| Risk | Effect | Response |
| --- | --- | --- |
| A driver fault at a customer | Loss of trust | E02 before everything; WinDivert as fallback; pilots in stages |
| Signing takes long | Delays 0.4 | Start at 0.1 |
| Scope too large for the team | Nothing gets finished | Respect the order. If something must go, postpone macOS or ingress, never security |
| Others advance on Windows | Less difference | Linkerd, through Buoyant's commercial product, already has Windows containers and a signed driver for Windows Server 2025 ([docs](https://docs.buoyant.io/buoyant-enterprise-linkerd/latest/features/windows-mesh-expansion/)). Focus on what differs: no Kubernetes required, Windows and Linux as equals, open storage choice |
| Windows containers behave differently | Kubernetes on Windows does not work | Early experiment, preview only |
| One person knows everything | Project stops | Documentation and decision records from 0.1 |
| AGPL keeps some companies away | Fewer adopters | Explain in the evaluator documentation what AGPL asks and what it does not; the CLA allows a commercial license for those who need one |
| External code arrives before the CLA | The owner can no longer relicense alone | Require the CLA (E21-13) before accepting the first external pull request |

## First ten tasks

In this order. They are small or unblock others.

1. E01-1 Make the control plane compile on Linux
2. E08-1 Test that reproduces the duplicate address, then E08-2
3. E10-1 Align the retry names
4. E06-6 Fix the health cache
5. E01-2 CI for the two Go projects
6. E21-12 and E21-13 Switch to AGPLv3 and require the CLA, before the first external contribution
7. E02-1 Safe teardown in the driver
8. E02-2 Safe filter context
9. E05-2 Admin API only on loopback until it has TLS
10. E04-1 Fix the TLS client cache
