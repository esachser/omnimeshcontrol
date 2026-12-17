# E05. Control plane access security

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | 0.2 | M | omnimeshcontrol | E01 |

> Public version. Details of open security work are kept private until they are fixed.

## Where it stands

Agents connect on port 9091, with mTLS when SPIRE is enabled. Administrators use `omnimeshctl`. Omnimesh is in development: run it only on a trusted development network.

## Proposal

Secure by default: TLS, mTLS and OIDC authentication, roles (viewer, operator, security, admin) with namespace scope, an audit log, and contexts in `omnimeshctl`.

## Tasks

- [ ] E05-1 TLS for administration
- [ ] E05-2 Safe default addresses
- [ ] E05-3 Configuration checks at start
- [ ] E05-4 Authentication: mTLS, then OIDC
- [ ] E05-5 Roles with namespace scope
- [ ] E05-6 Audit log
- [ ] E05-7 SPIRE server connection
- [ ] E05-8 Correct gRPC status codes
- [ ] E05-9 Emergency access procedure

## Done when

- Access is authenticated and authorized in a default installation.
- Every change can be traced to an identity.
