# E07. Control plane reliability and high availability

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P1 | 0.3 | L | omnimeshcontrol | E01, E06 |

## Where it stands

State is in an external etcd, nodes are tracked with leases, and changes are distributed through watches. RFC-0002 describes an embedded etcd cluster, which is not what the code does.

## What is incorrect or missing

| # | Finding | Consequence |
| --- | --- | --- |
| 1 | Leader election exists but nothing calls `Campaign`. | No instance ever becomes leader |
| 2 | When a watch channel closes, each update service returns without error and is not restarted. | The control plane keeps running but stops distributing that type of change, with no alarm |
| 3 | List and watch are not joined by a revision. | Changes between the two are lost. Fixed for the route distributor at startup (CI caught it); the general fix is E07-1 |
| 4 | Watch errors, including compaction, are not checked. | Same as 2 |
| 5 | `etcd_route_distributor.handleEvent` uses a route that may be nil. | Possible panic. The package has no tests |
| 6 | Health is stored as namespace/service/route, without the node. | Two nodes that use the same route name overwrite each other |
| 7 | Callbacks for a lost node run only in the instance that tracked it. | If that instance dies, the behaviour is untested |
| 8 | Deleting a service removes DNS, identity and address first, and the resource last. | A failure in the last step leaves a broken service that still exists |

All from reading the code.

## Proposal

Use one shared pattern, a **reconciling watcher**: list at a revision, watch from it, and on any error list again and compare. Move multi-step writes (address, identity, resource, DNS) to a loop that converges from desired to actual state, so that a failed step is retried and not left half done. Keep all instances active for agents, and use the leader only for single-writer work such as cleanup.

Replace RFC-0002 with the real storage decision.

## Tasks

- [ ] E07-1 Reconciling watcher, with tests for close, error and compaction (2, 3, 4)
- [ ] E07-2 Use it in the six update services and the route distributor (5)
- [ ] E07-3 Node id in the health key, with migration (6)
- [ ] E07-4 Start the leader campaign and define the leader's duties (1, 7)
- [ ] E07-5 Reconcile loop for service create, update and delete (8)
- [ ] E07-6 Readiness that reflects storage, watchers and SPIRE
- [ ] E07-7 Failure tests: kill the leader, partition storage, restart storage
- [ ] E07-8 Backup and restore, tested and documented

## Done when

- With three instances, stopping any one causes no data plane interruption and no lost change.
- A 10 minute storage outage recovers without manual action.
- A restore from backup has been practised, documented and timed.
