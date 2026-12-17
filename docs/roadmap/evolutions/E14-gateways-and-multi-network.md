# E14. Gateways and multiple networks

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P1 | 0.5 | L | omnimeshdp, omnimeshcontrol | E04, E06 |

## Where it stands

`NetworkTarget` describes a network and its gateway address, and the control plane sends that address to agents (RFC-0006). I found no component that **is** the gateway: nothing receives a tunnel and forwards it to another node. *[read, confirmed by search]*

The full snapshot gives a gateway address only when the two nodes are on different networks. The incremental update gives it whenever the destination's network has one, without comparing. So nodes on the same network may be told to use the gateway until the next snapshot. *[read]* `scope_app.go` and `route_app.go` `broadcastUpdate`

## What is missing

| Gateway | Purpose | In 1.0 |
| --- | --- | --- |
| East-west | Joins two networks of the same mesh | Yes |
| Ingress | Lets clients outside the mesh call a service | Yes, basic TLS and HTTP |
| Egress | Controlled exit to external services | Yes, allow list |
| Federation | Trust between meshes of different companies or domains | After 1.0 |

## Proposal

Use the same binary with a gateway role, reusing the HBONE server. The east-west gateway must not open the inner encryption: source and destination keep end-to-end mTLS, and the gateway only forwards, choosing by destination name. Ingress uses Gateway API resources, also outside Kubernetes.

## Tasks

- [ ] E14-1 Fix the gateway address in incremental updates
- [ ] E14-2 RFC: double tunnel, identity at each hop, loop prevention
- [ ] E14-3 East-west gateway, with two replicas and failover
- [ ] E14-4 Prefer the local network, and use the remote one on failure
- [ ] E14-5 Ingress, with certificates from files or ACME
- [ ] E14-6 Egress: `ExternalService` resource and a default deny option
- [ ] E14-7 Tests between networks with overlapping private addresses

## Done when

- Two networks with the same private ranges talk through gateways, and losing one gateway does not stop traffic.
- A gateway operator cannot read the traffic that crosses it.
