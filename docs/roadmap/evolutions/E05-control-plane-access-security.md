# E05. Control plane access security

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | 0.2 | M | omnimeshcontrol | E01 |

## Where it stands

Agents connect on port 9091, with mTLS when SPIRE is enabled. Administrators use `omnimeshctl` against port 9090.

## What is incorrect or missing

- **The admin API has no TLS, no authentication and no authorization, and listens on all interfaces.** Whoever reaches port 9090 can create an allow-all policy or delete every service. *[read]* `cmd/omnimeshcontrol/main.go`
- `omnimeshctl` only supports insecure connections. *[read]* `commands/root.go:50`
- If both addresses are equal, the agent service is also served without TLS, even with SPIRE enabled. *[read]*
- SPIRE is off by default in the control plane and on by default in the data plane. *[read]*
- The connection to the SPIRE server accepts any SPIFFE identity (`AuthorizeAny`), or runs without TLS when no certificate is set. *[read]* `spire.go:581`, `:608`
- There is no audit record of who changed what.
- Many validation errors reach the client as `Internal`, so automation cannot tell bad input from an outage. *[read]*

## Proposal

Secure by default, with one explicit `--insecure-dev` switch that binds only to loopback and logs a warning.

| Concern | Proposal |
| --- | --- |
| Transport | TLS always, with certificates from SPIRE or files |
| Authentication | mTLS client certificates first, then OIDC for people and CI |
| Authorization | Roles: viewer, operator (per namespace), security (policies), admin |
| Audit | One structured event per write: who, what, before, after, result. Sent to a file, OpenTelemetry logs or the Windows Event Log |
| Client | Contexts in `omnimeshctl`, as `kubectl` has |

## Tasks

- [ ] E05-1 TLS on the admin API and in `omnimeshctl`
- [ ] E05-2 Bind to loopback by default until TLS is configured
- [ ] E05-3 Refuse to start when agent and admin share an address with different security
- [ ] E05-4 mTLS authentication, then OIDC
- [ ] E05-5 Role-based access with namespace scope
- [ ] E05-6 Audit log
- [ ] E05-7 Expect the specific identity of the SPIRE server
- [ ] E05-8 Correct gRPC status codes
- [ ] E05-9 Emergency access procedure, documented and audited

## Done when

- A default installation rejects an anonymous write.
- An operator of namespace A cannot read or change namespace B.
- Every change can be traced to an identity, for the retention period that the operator sets.
