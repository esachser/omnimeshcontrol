# E02. Windows driver stability

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | 0.1 | M | OmnimeshCallout | none |

A fault here is a blue screen on a customer's server. This is the highest risk in the project.

## Where it stands

`Driver.c` (670 lines) registers a WFP callout at `ALE_CONNECT_REDIRECT_V4`, creates one filter per mesh subnet and redirects connections to the local proxy, passing on the original destination and process id. The approach is the right one for Windows.

All findings below come from reading the code; no crash was reproduced. Findings 1 to 7 are fixed. The fixed driver passed `test/driver-stability.ps1` in a virtual machine on 2026-12-17: a failure at each of 10 startup steps, 20 starts and stops, and 6,668 configurations while 674,416 connections were redirected. It passed again with the standard checks of Driver Verifier on, with 449,744 connections.

## What is incorrect

| # | Finding | Consequence |
| --- | --- | --- |
| 1 | The failure path of `DriverEntry` calls `OmnimeshCalloutEvtDriverContextDestroy(DriverObject)`, which reads a WDF file context from an object that is not one. | Probable blue screen whenever initialization fails |
| 2 | If the redirect handle cannot be created, `DriverEntry` returns with the callout registered and the engine open. | The callout points to unloaded code |
| 3 | `WdfDeviceInitFree` is called after `WdfDeviceCreate` succeeded and consumed the pointer. | Invalid free on later errors |
| 4 | The filter's raw context points at the file object's memory. On close, the filter is deleted and the memory freed without waiting for classify calls in flight. | Use after free under load when the agent stops |
| 5 | Unload destroys the redirect handle first and ignores the result of `FwpsCalloutUnregisterById`, which can be "device busy". | Crash or stuck unload |
| 6 | `OmnimeshCalloutCreate` returns without completing the request if `ExUuidCreate` fails. | The agent hangs when it opens the device |
| 7 | A second `SET_CONFIG` on the same handle overwrites `FilterId`. | Leaked filter |
| 8 | Short buffers and unknown control codes, including the declared `IOCTL_MESH_GET_PID`, complete with success. | The agent believes that a failed setup worked |
| 9 | The filter has no protocol condition. | Connected UDP to mesh addresses is sent to a TCP proxy port |
| 10 | `proxy_ip` is ignored. If the application bound a specific local address, the destination becomes that address, while the proxy listens on `127.0.0.1`. | Those connections fail |
| 11 | No call to `FwpsQueryConnectionRedirectState`. | Loops or conflicts with other products that redirect |
| 12 | If redirection fails, the connection is allowed. | Traffic leaves without encryption or policy, silently |

Also: unused template code (`Device.c`, `Queue.c`), a `static` global declared in a header, and comments with broken encoding or about an older Rust agent.

## What could be better

- A version handshake between agent and driver.
- A choice between fail-open and fail-closed, with closed as the default for protected subnets.
- Counters that the agent can read: redirected, failed, skipped.

## Proposal

Give each filter a rule id instead of a pointer. The classify callback copies the rule while it holds a lock, so a rule can be freed at any time. (The first proposal was a reference-counted context.) Write one teardown routine used by both the failure path and unload: delete filters, unregister the callout (retry while busy), destroy the redirect handle, close the engine. Validate every IOCTL field and return real errors.

## Tasks

- [x] E02-1 One ordered teardown for `DriverEntry` failure and unload (1, 2, 3, 5)
- [x] E02-2 Filter context that cannot be used after it is freed (4)
- [x] E02-3 Complete every request on every path (6)
- [ ] E02-4 Strict IOCTL validation (8). One config per handle (7) is done
- [ ] E02-5 TCP-only condition, honour `proxy_ip`, check the redirect state (9, 10, 11)
- [ ] E02-6 Fail-closed option and counters (12)
- [ ] E02-7 Version handshake IOCTL
- [ ] E02-8 Remove dead code, fix encoding, comments in English
- [ ] E02-9 Run Driver Verifier, Static Driver Verifier and CodeQL for drivers (Driver Verifier done)
- [ ] E02-10 Stress test: open and close the agent in a loop under connection load, with Verifier on

## Done when

- 24 hours of the stress test under Driver Verifier without a crash or leak.
- Failure injection at each initialization step leaves the system clean.
- Static analysis reports no must-fix issue.
