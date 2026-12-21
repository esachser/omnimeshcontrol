# E06. Agent identity binding and stream correctness

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | 0.2 | M | omnimeshcontrol, omnimeshdp | E01 |

## Where it stands

Each agent keeps one bidirectional stream with the control plane, receives a full snapshot and then incremental updates, and keeps its last configuration if the control plane goes away. That last property is valuable and must be preserved.

## What is incorrect

All from reading the code.

| # | Finding | Consequence |
| --- | --- | --- |
| 1 | The agent's SPIFFE ID is only logged. It is not compared with the node id or with the services it announces. | Any accepted agent can register as another node, or announce any service and receive its traffic. Fixed in E06-1 and E06-2 |
| 2 | `stream.Send` is called from several goroutines with no lock per stream. gRPC for Go does not allow that. | Corrupted messages or a crash under load. Fixed in E06-3 |
| 3 | The stream joins the active list before its snapshot is sent. | An update may arrive first and then be overwritten by an older snapshot. Fixed in E06-3: the snapshot always comes first |
| 4 | When an old stream ends, it removes the node's entry without checking that it is still the current one. | A fast reconnect can disconnect the new stream and expire the node. Fixed in E06-5 |
| 5 | Every update goes to every agent and waits for all of them. | One slow agent delays the whole mesh. Fixed in E06-3 |
| 6 | In the agent, removing one service deletes **all** cached health reports, because a condition compares a key with itself (`agent/control_plane.go`, `SendServiceUpdates`). | Wrong health after the next reconnect |
| 7 | The agent needs the control plane at first start, and reconnects at a fixed interval. | No start during an outage, and a reconnect storm after it. Fixed in E06-7 |
| 8 | The control plane's default Windows selector was `windows:process-name:<service>.exe`, which SPIRE's Windows attestor does not produce (found 2026-12-20, checked against SPIRE's attestor docs). Tests also used `unix:pid`, which does not exist either. | On Windows, the SPIRE entries created for services never matched a process, so no service received an SVID |
| 9 | The snapshot includes the routes of nodes that are draining, and the later removal of those routes is not announced, because connected agents were told when the drain began (`scope_app.go`, `etcd_route_distributor.go`; found 2026-12-21). | An agent that gets a snapshot during a drain keeps routes to a node that is gone, until its next snapshot. Fixed: the snapshot leaves these routes out |
| 10 | A node that drains and then registers again, before its old lease ends, still counts as draining in the control plane (`node_update_app.go`; found 2026-12-21). | When it later loses a route, agents are not told and keep the route. Fixed: registering again ends the drain |
| 11 | Route changes were announced from three places (the route service, the etcd route watch and the node watch), with no order between them (`route_app.go`, `etcd_route_distributor.go`, `node_update_app.go`; found 2026-12-21). | When a node drains and quickly registers again, a late removal can delete its new routes in every agent until their next snapshot. In other orders agents keep a route to a node that is gone. Fixed: only the etcd route distributor announces route changes. It was reproduced only by a test that chooses the order of the events; 120 real drains on the old code did not show it |

## Proposal

- No list of services per node. A node proves each service it announces with a short-lived JWT-SVID of that service, and the data path requires the destination service's own SVID (E04-3). Which nodes may serve a service is decided only by that service's SPIRE selectors ([RFC-0007](../../../rfcs/rfc-0007-node-identity-and-enrollment.md)).
- One sender goroutine and one bounded queue per stream. If a queue overflows, drop it and send a fresh snapshot.
- Number every configuration version. Agents acknowledge the version they applied, which also gives operators a "configuration in sync" view.
- Store the last good configuration on disk, protected by file permissions, and use it at start.

## Tasks

- [x] E06-1 Bind the SPIFFE ID to the node id (1). Node identity and enrollment are in [RFC-0007](../../../rfcs/rfc-0007-node-identity-and-enrollment.md)
- [x] E06-2 Accept an announced service only with a valid JWT-SVID of that service, made for the announcing node (1). No per-node grant list (RFC-0007)
- [x] E06-3 One sender and one queue per stream (2, 3, 5)
- [x] E06-4 Number the messages of each agent stream; agents confirm what they applied, and connect again when one is missing. The number is per connection; a mesh-wide version belongs to [E07](E07-control-plane-reliability-and-ha.md), and showing the status in `omnimeshctl` to E16-4. Route changes are announced from one place (11)
- [x] E06-5 Check that the stream is still current on cleanup (4)
- [x] E06-6 Fix the health cache (6)
- [x] E06-7 Backoff with jitter, and a snapshot on disk (7)
- [ ] E06-8 Race tests with 1,000 simulated agents that connect and drop
- [x] E06-9 Use only selectors that SPIRE produces: no default or operator-wide selectors (each service owner declares the service's own `selectorSets`), and the control plane refuses unknown `windows:` and `unix:` selector kinds at startup and when it registers a service in SPIRE (8)

## Done when

- An agent with a valid certificate cannot announce a service whose SVID it cannot obtain.
- The race detector is clean in the simulation.
- An agent restarts and serves traffic while the control plane is down.
