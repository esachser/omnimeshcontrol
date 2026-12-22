# Standards

Omnimesh uses published standards for identity, TLS and tunnels, so that people can look up how a part works and use common tools with it. This page covers the control plane and its connection to the agents. For the connections between agents, see `spec/standards.md` in omnimeshdp.

When you add a mechanism, look for a standard and for another project that uses it first. If something must be our own, add it to the last table with the reason.

## Identity and TLS

| Part | Standard | Code |
|---|---|---|
| Identity of services and nodes | [SPIFFE ID](https://github.com/spiffe/spiffe/blob/main/standards/SPIFFE-ID.md) | `internal/domain/model/identity.go` |
| Certificates of the control plane and the nodes | [X.509-SVID](https://github.com/spiffe/spiffe/blob/main/standards/X509-SVID.md) over TLS, at least version 1.2 | `internal/adapter/outbound/spire` |
| Trust bundles | [SPIFFE Workload API](https://github.com/spiffe/spiffe/blob/main/standards/SPIFFE_Workload_API.md), with the go-spiffe library | `internal/adapter/outbound/spire` |
| Proof of each announced service | [JWT-SVID](https://github.com/spiffe/spiffe/blob/main/standards/JWT-SVID.md) with the node as audience | `internal/adapter/inbound/grpcadapter/service_proof.go` |
| End of a node's certificate | Validity period ([RFC 5280 section 4.1.2.5](https://www.rfc-editor.org/rfc/rfc5280#section-4.1.2.5)). The stream ends with the gRPC status `UNAVAILABLE`, which tells a client to try again | `internal/adapter/inbound/grpcadapter/agent_server.go` |

## Communication and observability

| Part | Standard | Code |
|---|---|---|
| Control API and agent stream | [gRPC](https://grpc.io/docs/) with Protocol Buffers | `api/proto`, `internal/adapter/inbound/grpcadapter` |
| Metrics and traces | [OpenTelemetry](https://opentelemetry.io/docs/specs/otel/), see [RFC-0005](../rfcs/rfc-0005-observability.md) | `internal/adapter/outbound/otelmetrics`, `internal/adapter/outbound/oteltracing` |

## Our own

| Part | Why |
|---|---|
| Blocked nodes (`omnimeshctl node block`) | We found no standard to refuse a machine at once in all places. SPIRE can ban an agent, but certificates that were already issued stay valid. Teleport solves it the same way, with [locks](https://goteleport.com/docs/identity-governance/locking/) |
| Messages of the agent stream | They carry Omnimesh policies and node interception settings. xDS, which Envoy uses, is made for configuring Envoy |
| Path of the identities: `/omnimesh/node/<node id>`, `/ns/<namespace>/sa/<service>` | SPIFFE leaves the path to each system. The second one has the form that Istio uses |
| Audience `omnimesh:announce:<node SPIFFE ID>` | JWT-SVID leaves the value of the audience to each system |
