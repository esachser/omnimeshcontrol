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
| 1 | The agent's SPIFFE ID is only logged. It is not compared with the node id or with the services it announces. | Any accepted agent can register as another node, or announce any service and receive its traffic |
| 2 | `stream.Send` is called from several goroutines with no lock per stream. gRPC for Go does not allow that. | Corrupted messages or a crash under load |
| 3 | The stream joins the active list before its snapshot is sent. | An update may arrive first and then be overwritten by an older snapshot |
| 4 | When an old stream ends, it removes the node's entry without checking that it is still the current one. | A fast reconnect can disconnect the new stream and expire the node |
| 5 | Every update goes to every agent and waits for all of them. | One slow agent delays the whole mesh |
| 6 | In the agent, removing one service deletes **all** cached health reports, because a condition compares a key with itself (`agent/control_plane.go`, `SendServiceUpdates`). | Wrong health after the next reconnect |
| 7 | The agent needs the control plane at first start, and reconnects at a fixed interval. | No start during an outage, and a reconnect storm after it |

## Proposal

- Register nodes as resources, or derive them from the SPIRE agent identity, with the list of services each node may announce. Reject the rest.
- One sender goroutine and one bounded queue per stream. If a queue overflows, drop it and send a fresh snapshot.
- Number every configuration version. Agents acknowledge the version they applied, which also gives operators a "configuration in sync" view.
- Store the last good configuration on disk, protected by file permissions, and use it at start.

## Tasks

- [x] E06-1 Bind the SPIFFE ID to the node id (1). Node identity and enrollment are in [RFC-0007](../../../rfcs/rfc-0007-node-identity-and-enrollment.md)
- [ ] E06-2 Authorize announced services per node (1), with `omnimeshctl node enroll <node id>` creating the node's SPIRE entry (RFC-0007)
- [ ] E06-3 One sender and one queue per stream (2, 5)
- [ ] E06-4 Versioned snapshot and updates, with acknowledgement (3)
- [ ] E06-5 Check that the stream is still current on cleanup (4)
- [x] E06-6 Fix the health cache (6)
- [ ] E06-7 Backoff with jitter, and a snapshot on disk (7)
- [ ] E06-8 Race tests with 1,000 simulated agents that connect and drop

## Done when

- An agent with a valid certificate cannot announce a service it was not granted.
- The race detector is clean in the simulation.
- An agent restarts and serves traffic while the control plane is down.
