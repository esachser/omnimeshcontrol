# E04. Data plane identity and TLS hardening

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | 0.2 | M | omnimeshdp | E01 |

Identity is the core promise of the mesh. These issues can weaken it without any visible error.

## Where it stands

The agent asks SPIRE for the certificate of the calling process and opens an mTLS tunnel (HBONE, port 15008) in that name. The authorization engine is well built: compiled snapshots, deny first, default deny, 77% test coverage.

## What is incorrect

All from reading the code. Findings 1, 2, 5, 6, 7, 8 and 9 were reproduced, in tests.

| # | Finding | Where | Consequence |
| --- | --- | --- | --- |
| 1 | TLS clients are cached by the **memory address** of the TLS configuration, and a new configuration is built per call. | `hbone/client.go` `getClient` | No connection reuse, unbounded memory growth and, if an address is reused after garbage collection, a connection could go out with **another service's identity**. Reproduced in a test (41 of 320 parallel tunnels) and fixed in E04-1 |
| 2 | The certificate cache is keyed by process id only and never pruned. | `spiffe/delegated_provider.go` | A new process that gets a recycled id may receive the previous one's identity. Fixed in E04-2 |
| 3 | The client accepts any certificate of the trust domain as the destination. | `delegated_provider.go` | Any workload with a certificate can pose as a destination node. Fixed in E04-3: the caller requires the destination service's own SVID |
| 4 | With no bundle source, `InsecureSkipVerify` is set. | same | The server is not verified at all. Fixed in E04-3: no mTLS client is built without a bundle |
| 5 | If server TLS cannot be set up, the error is swallowed and the server can run in clear text, where the caller identity is read from a plain header. | `orchestrator.go`, `hbone/server.go` | Spoofable identity. The engine denies unverified callers by default when SPIRE is on, which limits the damage. Fixed in E04-4: the agent no longer starts |
| 6 | When the service id is missing or unknown, the server dials the address given by the caller. | `hbone/server.go` | With a policy that allows any destination, or in permissive or dry-run mode, the node becomes an open relay. Strict mode without such a policy denies it. Fixed in E04-5 |
| 7 | Port rules use the port that the **caller claims** in `x-omnimesh-real-dest`, while the connection goes to the registered service port. | same | `destinationPorts` restrictions can be bypassed. Fixed in E04-5 |
| 8 | A policy with action `DRY_RUN` **allows** traffic that default deny would have blocked. | `authz/engine.go`, step 6 | Adding a policy "just to log" can open access. It may be intended, but must be decided and documented. Decided and fixed in E04-6: it only logs |
| 9 | If the driver is absent, startup logs success and the error only appears later in the log. | `orchestrator.go`, WFP `Run` | Services look protected but are not. Fixed in E04-7: startup waits for capture, and `/readyz` reports it |
| 10 | The source node is read from `x-omnimesh-source-node`, which the caller writes and the receiver cannot verify. | `hbone/server.go`, `authz/engine.go` | Any instance of a service can pass a rule that selects source instances by label, by naming another node, an unknown node or none. Labels of another service cannot be borrowed. Found by the E04-8 tests. Fixed by E04-10: the calling agent proves its node with a signed token |
| 11 | When a process matches the SPIRE selectors of two services, the agent uses the first certificate SPIRE returns. | `spiffe/delegated_provider.go` | A process could call with another service's identity, and a valid tunnel could be refused. Found on 2026-12-21 by testing E04-3 against a real SPIRE agent. Fixed: the agent answers as the service asked for, refuses calls from such a process, and logs a warning |
| 12 | The receiving agent checks the caller's certificate only in the TLS handshake. | `hbone/server.go` | A connection that stays open is usable after the certificate expired, also for new tunnels, so banning a node in SPIRE does not end its open connections. Found on 2026-12-21 and reproduced in a test. The control plane's agent stream had the same gap. New tunnels fixed in E04-11, and E04-12 ends open ones when an operator blocks the node |
| 13 | The calling agent checks the certificate of the destination service only in the TLS handshake. | `hbone/tls_clients.go` | A banned node that receives connections keeps the ones that are already open, and new tunnels on them, after its certificates expired. Found on 2026-12-21 by reading the code, then reproduced in a test. New tunnels fixed in E04-13, and E04-12 ends open ones when an operator blocks the node |
| 14 | A `CONNECT` request names the address of the receiving agent as its target, and carries the destination in `x-omnimesh-real-dest`. | `hbone/client.go`, `hbone/server.go` | It works, but it is not what the standard says, so other HTTP tools and people cannot read our tunnels as usual. Found on 2026-12-22 in a review against the RFCs |

## Proposal

- Key TLS clients by SPIFFE ID, certificate serial and host, with idle eviction.
- Key the certificate cache by process id **plus process creation time**.
- Make the control plane send each node's expected SPIFFE ID, and verify it in the client.
- Dial only services registered locally. Stop using the caller-supplied address as a destination.
- Authorize on the port that will really be dialed.
- Fail closed: no TLS means no listener, no interception means not ready.

## Tasks

- [x] E04-1 Fix the TLS client cache, with a test that runs two identities in parallel (1)
- [x] E04-2 Fix and prune the certificate cache (2)
- [x] E04-3 Verify the destination's identity (3, 4): the receiving agent presents the destination service's SVID, the caller requires exactly that identity, and the expected identity becomes part of the TLS client cache key ([RFC-0007](../../../rfcs/rfc-0007-node-identity-and-enrollment.md))
- [x] E04-4 Fail closed on TLS and SPIRE errors, with one explicit development flag (5)
- [x] E04-5 Remove dialing by header (6) and authorize on the dialed port (7)
- [x] E04-6 Decide the meaning of a `DRY_RUN` policy (8). Decided on 2026-12-18: log only, never change the result
- [x] E04-7 Report ready only when interception is active (9)
- [x] E04-8 Negative tests: wrong identity, expired certificate, foreign trust domain, forged headers. They found finding 10
- [x] E04-9 Make dry run a flag on any `ALLOW` or `DENY` policy instead of a third action, so both new deny rules and new allow rules can be tested before they are enforced. The agent evaluates a shadow decision with the flagged policies and logs where it differs from the real one. A flagged policy never changes traffic or the dependency graph. The `DRY_RUN` action stays accepted and means a flagged `DENY`. Touches the API, the control plane, `omnimeshctl` and the agent
- [x] E04-10 Verify the source node of a tunnel (10), so source label rules hold between instances of one service; needs a node identity from [E06](E06-agent-identity-and-stream.md)
- [x] E04-11 Refuse new tunnels on a connection when the caller's certificate expired (12). Open tunnels stay, unless `spire.disconnect_expired_cert` is on. The control plane ends an agent's stream in the same way, and the agent connects again
- [x] E04-12 Block a node: `omnimeshctl node block <node id>` makes the control plane tell all other agents to refuse the node at once, in both directions, close its open connections, and refuse its registration. Open connections are also checked again when a policy changes, as Istio and Linkerd do, and closed if they are no longer allowed. The blocked node cannot prevent that. It is always an explicit decision of an operator: refusing every node that looks down would cut healthy nodes during an outage. Needs E04-10, because a receiving agent must know for certain which node calls
- [x] E04-13 Open no new tunnels on a connection when the certificate of the destination service expired (13). Open tunnels stay, with the same setting. The first version of E04-11 and E04-13 closed connections and renewed those of healthy services with a protocol of our own. That was removed on 2026-12-22: Istio and Linkerd keep open connections too, and end them by decision, which is E04-12
- [ ] E04-14 Send the destination of a tunnel as the target of `CONNECT`, as RFC 9110 section 9.3.6 says and Istio does (14)

## Done when

- Every finding has a test that failed before the fix.
- Stopping SPIRE, removing the driver or corrupting the certificate never results in clear text traffic.
- Memory stays flat after one million short connections.
