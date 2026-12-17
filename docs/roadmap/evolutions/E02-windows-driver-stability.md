# E02. Windows driver stability

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | 0.1 | M | OmnimeshCallout | none |

> Public version. Details of open security work are kept private until they are fixed.

## Where it stands

The driver registers a Windows Filtering Platform callout, creates one filter per mesh subnet and redirects connections to the local agent, passing on the original destination and the process id. It is a prototype and needs a stability pass before it is used on servers that matter.

## Proposal

One ordered teardown routine, clear ownership of resources, strict validation of requests, and a version handshake between agent and driver.

## Tasks

- [ ] E02-1 Ordered teardown
- [ ] E02-2 Filter context lifetime
- [ ] E02-3 Request completion
- [ ] E02-4 Request validation
- [ ] E02-5 Connection conditions and redirect state
- [ ] E02-6 Failure mode option and counters
- [ ] E02-7 Version handshake
- [ ] E02-8 Remove unused code; comments in English
- [ ] E02-9 Driver Verifier, Static Driver Verifier and CodeQL for drivers
- [ ] E02-10 Stress test under connection load

## Done when

- 24 hours of the stress test under Driver Verifier without a fault.
- Static analysis reports no must-fix issue.
