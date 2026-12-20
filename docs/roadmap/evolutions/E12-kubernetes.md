# E12. Kubernetes support

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P1 | 0.5 | XL | all, plus new charts | E04, E06, E07, E11 |

## Where it stands

Nothing yet: no container images, charts, controllers or pod support. The resource model looks like Kubernetes (`apiVersion`, `kind`, `spec`) but is served by the control plane's own API.

## Point of view

Most meshes start in Kubernetes and extend outward. Omnimesh starts at the operating system, and treats **a cluster as one more place where services run**. The goal for 1.0 is that a pod and a Windows service call each other by name, with identity and policy, and neither needs to know where the other lives. It is not to replace Istio inside a cluster.

## What has to be solved

| Topic | Problem | Proposal |
| --- | --- | --- |
| Traffic capture | The current Linux rules see only the host network. Pods have their own | A DaemonSet agent that sets rules **inside each pod's network namespace**, with a chained CNI plugin to close the gap at pod start |
| Process identity | The agent looks up processes in its own `/proc` | Host process access, plus lookup in the pod's namespace |
| SPIFFE ID | Omnimesh uses `/ns/<namespace>/sa/<service name>`. In Kubernetes, `sa` normally means **service account** | Decide once, before the API freezes. Recommendation: keep the path, and fill it with the service account inside Kubernetes |
| Service discovery | Two sources of truth: Kubernetes and the control plane | A controller publishes labelled Services and EndpointSlices to the mesh, and mesh services appear in the cluster |
| Addresses | Mesh addresses next to ClusterIPs | Keep mesh addresses, capture both |
| API | Own kinds or standard ones | Own kinds as CRDs, plus Gateway API routes |
| Storage | etcd or PostgreSQL | Never the cluster's own etcd |

Gateway API for mesh traffic (routes attached to a Service) has been in the Standard channel since v1.1.0 and is considered stable ([documentation](https://gateway-api.sigs.k8s.io/docs/mesh/)). Adopting it avoids inventing another routing language.

## Windows nodes

This is where Omnimesh could stand out, and also the least certain part. Open questions, to test before promising anything:

- Does the WFP callout see connections from process-isolated containers, and can it redirect them to a proxy outside the container's network compartment? The current redirect to `127.0.0.1` probably does not work there. *[guess]*
- Hyper-V isolated containers have their own kernel, so the host driver probably does not see their connections. *[guess]*
- SPIRE documents its Kubernetes attestor for Windows since 1.4.0 ([SPIRE docs](https://spiffe.io/docs/latest/deploying/using_spire/)). The delegated API on Windows nodes still has to be tested.

Recommendation: Linux nodes in 1.0, Windows nodes as a preview.

## Tasks

- [ ] E12-1 RFC: capture, identity, discovery and API mapping
- [ ] E12-2 Signed multi-architecture images for agent and control plane
- [ ] E12-3 Helm chart: control plane, agent DaemonSet, SPIRE as an option
- [ ] E12-4 Pod traffic capture, opt-in by namespace label
- [ ] E12-5 Pod identity through SPIRE, and node identity for the agent DaemonSet with one `ClusterSPIFFEID` rule using `{{ .PodSpec.NodeName }}` (RFC-0007; confirm the template variable)
- [ ] E12-6 Discovery controller, in both directions
- [ ] E12-7 CRDs with validation, and status on each resource
- [ ] E12-8 Gateway API HTTPRoute attached to Services; run the mesh conformance tests
- [ ] E12-9 Graceful drain when pods stop
- [ ] E12-10 Test with common CNIs: Calico, Cilium, Azure CNI, AWS VPC CNI
- [ ] E12-11 Network policy guidance (port 15008)
- [ ] E12-12 Windows node experiment that answers the questions above
- [ ] E12-13 Upgrade agents without dropping pod connections

## Done when

- `helm install` on a new cluster gives a working mesh by following only the documentation.
- A pod calls a service on a Windows server outside the cluster, and the reverse, with mTLS and a policy that can deny it.
- The suite passes on two managed Kubernetes services and on kind.
