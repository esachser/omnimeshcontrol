# RFC-0007: Node Identity and Enrollment

Status: **Accepted** (2026-12-20). The check at connect time is implemented by roadmap task E06-1. Kubernetes enrollment is planned in E12-5. Proof of announced services is planned in E06-2 and E04-3 (see "Which nodes may serve a service").

## Problem Statement

Each Omnimesh agent opens one stream to the control plane and registers with a node id taken from its own configuration. Until E06-1 the control plane logged the agent's SPIFFE ID but never compared it with that node id. Any agent holding a valid certificate of the trust domain could register as any node. It then received that node's configuration and the traffic routed to its services.

Two later checks depend on knowing which node an agent really is:

- E04-3: an agent verifies that the node it dials is the node it meant to reach.
- E04-10: a receiving agent verifies the source node a tunnel claims, so label rules hold between instances of one service.

Adding a node to the mesh must therefore be a deliberate, auditable act. This also applies when nodes come and go on their own, as in an autoscaled Kubernetes cluster.

## Proposal

### One identity per node

The agent of node `<node id>` holds the SVID

```
spiffe://<trust domain>/omnimesh/node/<node id>
```

- The path lies outside `ns/<namespace>/sa/<service>`, so a node is never mistaken for a service, and service policies never match a node.
- The format is a template with the placeholders `{trust_domain}` and `{node_id}`: `nodeIdentity.spiffeIdTemplate` in the control plane configuration file (`OMNIMESH_CONFIG`, see `configs/omnimeshcontrol.example.yaml`), overridden by `OMNIMESH_NODE_SPIFFE_ID_TEMPLATE`. The default is `spiffe://{trust_domain}/omnimesh/node/{node_id}`.
- A node id is 1 to 253 letters, digits, `.`, `-` or `_`, and not `.` or `..`. Kubernetes node names fit, and an id cannot change the path.

### SPIRE is the single point of admission

The control plane keeps **no list of nodes**. SPIRE decides which machine receives which node SVID, through node attestation and registration entries. When an agent connects with SPIRE enabled, the control plane:

1. Rejects a malformed node id (`InvalidArgument`).
2. Fills the template with the node id the agent registers with, and requires the peer's SPIFFE ID to be exactly that (`PermissionDenied` otherwise).

So a node enters the mesh only through a SPIRE entry. Deleting the entry removes it: its SVID is not renewed and expires within its short lifetime.

With SPIRE disabled (development only), no identity exists. Agents still register, and each stream logs a warning that the node identity was not checked.

```mermaid
sequenceDiagram
    participant Op as Operator or automation
    participant SS as SPIRE server
    participant SA as SPIRE agent (on the node)
    participant DP as Omnimesh agent
    participant CP as Control plane
    Op->>SS: entry: .../omnimesh/node/<node id> for the agent process
    SA->>SS: node attestation (k8s_psat, TPM, x509pop, cloud identity)
    DP->>SA: fetch own SVID (workload API)
    SA-->>DP: spiffe://<td>/omnimesh/node/<node id>
    DP->>CP: mTLS stream, RegisterNode(node id)
    CP->>CP: peer SPIFFE ID == template(node id)?
    CP-->>DP: snapshot, or PermissionDenied
```

### Enrollment on Kubernetes, including autoscaled nodes

1. The SPIRE agent DaemonSet attests each node with the Kubernetes PSAT attestor (`k8s_psat`). A node added by the autoscaler attests itself; nobody acts.
2. The Omnimesh agent runs as a DaemonSet. Its node id is the Kubernetes node name (`spec.nodeName`, through the downward API).
3. One `ClusterSPIFFEID` rule in the SPIRE Controller Manager gives the agent pods its identity, restricted to the agent's namespace and service account:

```yaml
apiVersion: spire.spiffe.io/v1alpha1
kind: ClusterSPIFFEID
metadata:
  name: omnimesh-node-agent
spec:
  spiffeIDTemplate: "spiffe://{{ .TrustDomain }}/omnimesh/node/{{ .PodSpec.NodeName }}"
  namespaceSelector:
    matchLabels:
      kubernetes.io/metadata.name: omnimesh-system
  podSelector:
    matchLabels:
      app.kubernetes.io/name: omnimeshdp
```

The deliberate act is admitting the cluster: writing this rule and the SPIRE trust for the cluster. Nodes added later join on their own, and only as themselves, because a pod can only get the name of the node it runs on. Using `{{ .PodSpec.NodeName }}` in the template must be confirmed on a test cluster (roadmap E12-5). The official examples show only namespace and service account.

### Enrollment of Windows and Linux servers

Each server gets one registration entry, parented to the SPIRE agent ID of that machine. That ID comes from a node attestor that proves the machine: `x509pop`, `tpm_devid`, or a cloud identity (`aws_iid`, `azure_msi`, `gcp_iit`).

```
spire-server entry create \
  -parentID spiffe://omnimesh.local/spire/agent/x509pop/<fingerprint> \
  -spiffeID spiffe://omnimesh.local/omnimesh/node/<node id> \
  -selector "windows:path:C:\Program Files\Omnimesh\omnimeshdp.exe"
```

The selector must be one that SPIRE's workload attestor produces. On Windows these are `user_sid`, `user_name`, `group_sid`, `group_name` and `service_name`, plus `path` and `sha256` when the attestor has `discover_workload_path = true`. On Linux, `unix:uid`, `unix:user`, `unix:path` and the like.

### Delegated identities on each machine

The mesh agent asks the local SPIRE agent for the identities of the service processes on its node, through the Delegated Identity API on the admin socket. The SPIRE agent allows this only to the SPIFFE IDs in `authorized_delegates`, matched exactly, so the SPIRE agent of each machine must list the node ID of that machine:

```
admin_socket_path = "/var/run/spire/admin/admin.sock"
authorized_delegates = ["spiffe://omnimesh.local/omnimesh/node/<node id>"]
```

The control plane does not use this API and does not need to be listed. The samples in `configs/` follow this.

### Which nodes may serve a service

The control plane keeps no list of the services each node may announce. A grant list per node would be one more thing to administer and would add little security. Instead, the right to serve a service is the right to hold that service's SVID, which only the service's own SPIRE selectors decide:

- **Data path (E04-3, implemented).** The receiving agent presents the destination service's SVID, fetched for the process behind the service port, and the calling agent requires exactly that identity. A node that falsely announces a service receives connections but cannot complete the handshake, so it sees no data.
  - The control plane sends each service's SPIFFE ID in `ServiceInfo.spiffe_id`; the format lives only in `model.ServiceSPIFFEID`.
  - The caller sends a hash of that ID as the TLS server name (`<32 hex>.hbone.omnimesh.invalid`), so the name is a valid DNS label and does not show the service name on the wire. It accepts only a leaf certificate whose single URI SAN is the ID, and the ID is part of its connection cache key.
  - The receiving agent finds the process listening on each local service's port (the TCP table on Windows, `/proc` on Linux), asks SPIRE for its SVID with the Delegated Identity API, and answers with the one whose ID matches the server name. A tunnel on that connection may only reach that service.
  - Each process should match the selectors of one service. If it matches more, the agent logs a warning. It still answers for each of them, but refuses the process's outgoing connections, because it cannot tell which service is calling.
  - Limits: the service's process must listen in the agent's network namespace, one process per port. macOS has no lookup yet (E13). There is no transition mode, so all agents must be upgraded together.
- **Announcement (E06-2, implemented).** The agent proves each service it announces with a short-lived JWT-SVID of that service. The control plane verifies it against the trust bundle and gives no route to a service without a valid proof, so a false announcement cannot divert traffic either.
  - The agent gets the token for the process listening on the service's port and sends it in `NodeServiceInfo.identity_token`, on registration and with each added service. Removing a service needs no token.
  - The audience is `omnimesh:announce:` followed by the node's SPIFFE ID (`model.ServiceProofAudience`). The control plane has already checked that ID over mTLS, so a token taken from one node is refused when another node sends it.
  - A refused service is logged and counted in `omnimesh.cp.identity.unproven_services.total`. It does not affect the node's other services.
  - When a node registers again, the control plane removes its earlier routes that the registration does not prove.
  - An agent that cannot prove a service yet, for example because its process has not started, tries again every 5 seconds and announces it once it can.
  - Limits: the proof is checked when a service is announced, not continuously. If the service stops later, health checks and the data path check above cover it. The agent is not told when the control plane refuses a service. With SPIRE enabled, agents without this change get no routes, so both sides must be upgraded together. Without SPIRE, nothing is checked.

### When a node was taken over

Somebody with administrator rights on a node can use the identities SPIRE gives to that node: the node's own and those of the services that run on it. They can do that without the Omnimesh agent, and also after they cut the node's connection to the control plane. They cannot use identities of other services, and other nodes keep applying their own policies. What ends their access is ending the identities:

1. Block the node: `omnimeshctl node block <node id> --reason "..."`, see below. With the second part of E04-12 (block a node), this takes effect at once, before its certificates expire.
2. Find the SPIFFE ID of the node's SPIRE agent with `spire-server agent list`, and ban it with `spire-server agent ban -spiffeID <id>`. A ban lasts until the agent is deleted in SPIRE. Do not use `agent evict`, because an evicted agent can attest again.
3. If the node had its own SPIRE entry (Windows and Linux servers), delete it.
4. The certificates the node already has stay valid until they expire. So keep their lifetime short: set `default_x509_svid_ttl` in the SPIRE server explicitly, for example to `1h`. The sample configuration that ships with SPIRE 1.15.5 uses `48h`.
5. When its certificates expire, the node cannot open new tunnels, and the control plane ends its stream. **Without step 1, connections between the node and other agents that are already open stay open**, in both directions. Agents with `spire.disconnect_expired_cert: true` close them when the certificates expire.
6. Install the node again before it returns, unblock it with `omnimeshctl node unblock <node id>`, and give the services that ran on it new secrets.

#### Blocking a node

`omnimeshctl node block` stores a `BlockedNode` resource. Teleport has the same with its [locks](https://goteleport.com/docs/identity-governance/locking/). A block has no end time.

```mermaid
sequenceDiagram
    participant O as Operator
    participant C as Control plane
    participant N as Blocked node
    participant A as Other agents
    O->>C: node block node-7
    C->>N: ends the stream (PermissionDenied)
    C->>A: blocked_nodes: node-7
    A--xN: close connections, refuse new ones
    N->>C: registers again
    C-->>N: PermissionDenied
```

- **Control plane** (done): it ends the node's stream and refuses its registration. When it cannot read whether a node is blocked, it does not accept it (`Unavailable`), and the agent tries again. Each instance also reads the list every 30 seconds, in case it missed a change.
- **Other agents** (second part of E04-12, not done yet): they get the list in their full configuration and in updates. They close all connections with the node, in both directions, and refuse new ones. No policy and no dry run can allow a blocked node. **Until this part is done, agents ignore the list**, so also block the node in the network.

What a block does not do:

- An agent without a connection to the control plane learns of it only when it connects again.
- Without SPIRE, nodes do not prove their id, so a blocked node can come back with another one. The command warns about this.
- The node keeps its SPIRE identities, so the steps in SPIRE above are still needed.
- Whoever reaches the admin API can unblock a node, because the API has no login yet (E05). It listens only on the local machine by default.

### When a certificate expires on an open connection

TLS verifies a certificate only when the connection opens, so Omnimesh also looks at the time later (E04-11, E04-13):

- **Agent to control plane.** The control plane ends the stream when the node's certificate expires, with the status `Unavailable`. The agent connects again with its new certificate.
- **Agent to agent.** Open tunnels stay, also after a certificate expires. A new tunnel needs a connection whose certificates are valid. New tunnels use a new connection in the last quarter of a certificate's life.

Istio and Linkerd also keep open connections when a certificate expires. They close them when a policy no longer allows the caller, and Omnimesh does that too (first part of E04-12). A node that is only banned in SPIRE keeps its open connections. `spire.disconnect_expired_cert: true` in the agent's configuration closes them when a certificate expires, but this also cuts long connections of healthy services, and the application must connect again.

An earlier version closed connections at the end of a certificate and renewed those of healthy services with a protocol of our own. It was removed on 2026-12-22, because we found no standard or other mesh that does this, and it was much code for others to learn. HTTP/2 forbids to authenticate again on an open connection (RFC 9113 section 9.2.3).

### Which node opens a tunnel

The TLS handshake between two agents shows the identities of the two services, not of the nodes. So the calling agent also proves its node (E04-10). With every tunnel it sends a JWT that it signs with the private key of its own node SVID, in the header `Proxy-Authorization: Bearer <token>` (RFC 9110 section 11.7.2):

| Part | Value |
|---|---|
| `x5c` header | The node certificate, so the receiver needs no other source for the key |
| `sub` | The node id |
| `aud` | The destination node, so a proof cannot be used against another node |
| `exp` | One minute after signing. The clocks of two nodes may differ by one more minute |

The receiving agent accepts it only if SPIRE issued the certificate, the certificate is still valid and it is the identity of the named node. Otherwise it refuses the tunnel with status 407. Policies, logs, metrics and the headers for the service use only this verified node.

- There is no transition mode: upgraded agents refuse agents that send no proof, so all agents must be upgraded together. The control plane does not change.
- The template of the node identity must be the same on every agent.
- If the labels of the calling instance are not known, an `ALLOW` policy that selects source labels does not match, and a `DENY` policy matches if any instance of the service has the labels.
- Two instances of one service on the same node with different labels still cannot be told apart.
- The proof is not bound to the TLS connection. A copied proof works for at most two minutes, towards the same destination node only, and the copier also needs a certificate of the calling service.

### Agent side

At startup the agent compares its own SVID with the identity of its configured node id. If they differ, it stops with a message that names both, instead of being refused by the control plane on every retry.

## Drawbacks and Trade-offs

- **An operator step per server.** Outside Kubernetes, each node needs a SPIRE entry before it can join. This is the intended admission step.
- **Node ids are restricted.** Ids with other characters (spaces, `/`, `:`) are now rejected. Such ids were already unsafe in storage keys and SPIFFE paths.
- **A renamed node is a new node.** The identity is the node id, so changing the id needs a new entry.
- **Template changes need care.** Changing the template requires new SPIRE entries for every node. Mixed templates are not supported.
- **Development without SPIRE has no admission.** This is accepted for development only. E05 covers refusing anonymous access in default installations.

## Alternatives Considered

- **A node registry in the control plane**, mapping node ids to allowed SPIFFE IDs. This gives two sources of truth that can disagree, and autoscaled nodes would need to be added to it by some controller anyway. SPIRE already attests machines, so it is the better single point.
- **Trusting the SPIRE agent's own ID** (`spiffe://<td>/spire/agent/...`). Its format depends on the attestor and does not carry the Omnimesh node id.

- **A JWT-SVID from SPIRE as the node proof.** It would need a call to SPIRE for each destination node. The agent already holds the node key, so it can sign the proof itself.

## References

- RFC-0001: Initial design (SPIFFE identities and mTLS)
- RFC-0004: Authorization (service identities)
- Roadmap: E06-1, E06-2, E04-3, E04-10, E04-11, E04-13, E12-5
- Published standards: [docs/standards.md](../docs/standards.md)
- SPIRE Controller Manager, `ClusterSPIFFEID`: https://github.com/spiffe/spire-controller-manager
