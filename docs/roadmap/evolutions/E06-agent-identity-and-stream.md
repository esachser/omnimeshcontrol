# E06. Agent identity binding and stream correctness

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | 0.2 | M | omnimeshcontrol, omnimeshdp | E01 |

> Public version. Details of open security work are kept private until they are fixed.

## Where it stands

Each agent keeps one bidirectional stream with the control plane, receives a snapshot and then updates, and keeps its last configuration if the control plane goes away.

## Proposal

Nodes as managed resources, one sender and one bounded queue per stream, numbered configuration versions with acknowledgement, and a configuration copy on disk.

## Tasks

- [ ] E06-1 Node identity
- [ ] E06-2 Node permissions
- [ ] E06-3 One sender and one queue per stream
- [ ] E06-4 Versioned snapshot and updates, with acknowledgement
- [ ] E06-5 Stream cleanup on reconnect
- [ ] E06-6 Health cache after service removal
- [ ] E06-7 Backoff with jitter, and a snapshot on disk
- [ ] E06-8 Race tests with 1,000 simulated agents

## Done when

- The race detector is clean in the simulation.
- An agent restarts and serves traffic while the control plane is down.
