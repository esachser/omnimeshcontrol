# E01. Build, CI and test foundation

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | 0.1 | M | all three | none |

## Where it stands

- Both Go modules build on Windows and every existing test that ran passed (checked 2026-12-15, Go 1.27.3). *[ran]*
- The data plane also compiles for Linux and macOS. *[ran]*
- Good coverage in the core packages: 87% in the data plane orchestrator, 77% in data plane authorization, 80% in the control plane codec. *[ran]*

## What is incorrect or missing

| Finding | Evidence |
| --- | --- |
| **The control plane does not compile for Linux or macOS.** `spire.go` calls `winio.DialPipeContext`, which only exists on Windows, with no build tag. | *[ran]* `GOOS=linux go build ./...` fails in `omnimeshcontrol/internal/adapter/outbound/spire/spire.go:546` |
| There is no CI in any of the three repositories. | *[read]* no `.github` directory |
| The etcd tests skip silently when neither Docker nor a local etcd is available, so a green run can hide untested storage. In my run the `etcdstore` package had 7.7% coverage. | *[ran]* |
| No automated tests for `routedist` (control plane), the data plane gRPC client, the WFP processor and the CLI. | *[ran]* 0% coverage |
| The data plane depends on the control plane through `replace => ../omnimeshcontrol`, so a clone of the data plane alone does not build. It also carries a second copy of the generated protobuf code. | *[read]* `omnimeshdp/go.mod:51` |
| README says Go 1.26+, `go.mod` needs 1.27.3. The installed `staticcheck` and `govulncheck` were built with older Go versions and could not analyse the code. | *[ran]* |
| No test starts a client, two agents, the control plane and a server together. | *[read]* |

Not checked: race detector (no C compiler on this machine), known vulnerabilities, static analysis.

## Proposal

1. Split the SPIRE dialer into `dial_windows.go` and `dial_other.go`, as the data plane already does in `internal/adapter/outbound/spiffe`.
2. Move the protobuf contract into its own versioned module, for example `omnimesh-api`, and drop the `replace` and the duplicate copy.
3. Run CI on every change: build matrix, vet, staticcheck, govulncheck, race tests, and integration tests with a real etcd (later also PostgreSQL).
4. Build an end-to-end lab that runs on a laptop and in CI: one control plane, a Windows node, a Linux node, SPIRE and two sample services.

## Tasks

- [x] E01-1 Make the control plane build for Linux, macOS and Windows
- [x] E01-2 CI matrix for the two Go repositories (windows, linux, macos; amd64, arm64)
- [x] E01-3 Integration tests fail, not skip, when CI has no etcd
- [ ] E01-4 Shared API module; remove `replace` and the duplicate generated code
- [ ] E01-5 Race detector, staticcheck and govulncheck as required checks (the race detector runs in omnimeshcontrol since 2026-12-21)
- [ ] E01-6 Contract tests between control plane and data plane for every message field (this would have caught the retry mismatch in [E10](E10-traffic-policy-enforcement.md))
- [ ] E01-7 End-to-end lab: Windows to Linux, Linux to Windows, allowed, denied, node lost
- [ ] E01-8 CI build for the driver (see [E03](E03-driver-build-signing-install.md))
- [ ] E01-9 Data plane tests wait for events instead of fixed sleeps (found when CI first ran; the ones that failed are fixed)

## Done when

- A fresh clone of each repository builds with one documented command.
- A change cannot merge with a failing build, test, race report or known vulnerability.
- The end-to-end lab runs unattended and reports pass or fail.
