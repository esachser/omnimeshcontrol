# E15. IPv6 and UDP

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P2 | 0.9 (safe behaviour), after 1.0 (full support) | L | all | E02, E08 |

## Where it stands

Omnimesh handles **TCP over IPv4 only**, from the driver to the address allocator. I did not find this limit stated clearly in the documentation.

## Why it matters before 1.0

Not for the feature, but for the surprise. Applications often prefer IPv6 when a name resolves to both. If a service can also be reached by IPv6 or UDP outside the mesh, that traffic goes around encryption and policy with no warning. On Windows, connected UDP to a mesh address is currently sent to a TCP port and lost ([E02](E02-windows-driver-stability.md)).

## Proposal

For 1.0:

- Mesh DNS answers only IPv4, and gives an explicit empty answer for IPv6.
- UDP to mesh addresses is blocked and counted, not lost.
- The limits are on the first page of the documentation.

After 1.0:

- IPv6: `ALE_CONNECT_REDIRECT_V6`, `ip6` rules, two addresses per service.
- UDP: datagrams over HBONE. Evaluate CONNECT-UDP (RFC 9298).

## Tasks

- [ ] E15-1 Document the limits
- [ ] E15-2 DNS behaviour for IPv6 questions
- [ ] E15-3 Block and count UDP to mesh addresses
- [ ] E15-4 Use address types, not `uint32`, in all new interfaces, so that IPv6 does not break the API
- [ ] E15-5 (after 1.0) IPv6 end to end
- [ ] E15-6 (after 1.0) UDP RFC and prototype

## Done when

For 1.0: in every supported configuration, IPv6 or UDP to a protected service is either blocked or visible in the logs.
