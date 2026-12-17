# E13. macOS support

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P1 | 0.6 | L | omnimeshdp, new extension | E01, E04 |

## Where it stands

The data plane compiles for macOS *[ran]*, but uses a processor that does nothing: no interception and no process identity. The control plane does not compile ([E01](E01-build-ci-and-tests.md)).

## Who it is for

Macs are mostly developer machines, not servers. The main case is a **developer who calls mesh services from a Mac with their own identity**, with no VPN and no change to the application. That is a reason to do outbound traffic first and inbound second.

## Options

| | Network Extension (transparent proxy) | Packet filter (`pf`) redirect |
| --- | --- | --- |
| Support by Apple | Official path | Works, but is not a supported base for products |
| Caller identity | The system provides the source application of each flow | Has to be looked up, with a race |
| Needs | Swift, Apple Developer account, entitlement, signature, notarization, approval by user or MDM | Root |
| Best for | The product | Development and CI |

Recommendation: prove the concept with `pf`, ship with the Network Extension.

What I confirmed: Apple's deployment note ([TN3134](https://developer.apple.com/documentation/technotes/tn3134-network-extension-provider-deployment)) allows system extensions to be distributed outside the App Store with a Developer ID. An Apple engineer says in the [developer forum](https://developer.apple.com/forums/thread/689824) that the extension must be embedded in an application in `/Applications`.

To verify: exact entitlements, MDM payload, and how to get a process id that SPIRE accepts from a flow.

**SPIRE has no pre-built macOS binaries** ([SPIRE docs](https://spiffe.io/docs/latest/deploying/using_spire/)). Omnimesh must build and sign its own agent, or use another source of identity on Macs, such as a certificate issued after company login. This decision can change the size of the work.

## Design

```text
application → Network Extension (Swift) → local socket → omnimeshdp (Go, launchd) → HBONE → mesh
```

Keep the extension minimal: decide whether a destination belongs to the mesh, then pass on the flow and its identity. All the logic stays in Go.

## Tasks

- [ ] E13-1 Open the Apple Developer account and request entitlements (**owner; depends on Apple**)
- [ ] E13-2 `pf` prototype behind the existing processor port
- [ ] E13-3 Decide the identity source on macOS
- [ ] E13-4 Network Extension, and the socket protocol with the agent
- [ ] E13-5 Mesh DNS on macOS (resolver entry or DNS proxy)
- [ ] E13-6 Signed and notarized package, launchd service, MDM profile example
- [ ] E13-7 Sleep, network change and VPN coexistence tests
- [ ] E13-8 Test on the two latest macOS versions, Apple silicon first

## Done when

- A signed package installs on a managed Mac without disabling any protection.
- `curl` and a browser reach a mesh service by name, with the right identity in the server's log.
- After sleep or a network change, traffic recovers without action.
