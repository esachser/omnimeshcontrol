# E08. Address management and resource consistency

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | 0.1 (duplicate address), 0.3 (rest) | M | omnimeshcontrol | E01 |

## The main bug

**Two namespaces created without a CIDR give the same mesh address to their first service.**

A namespace without a CIDR receives the default `100.64.0.0/10`. The address counter is kept per namespace and starts at the first address of the CIDR. So the first service of each such namespace gets `100.64.0.1`, the second gets `100.64.0.2`, and so on. Nothing checks whether the address is already used. Agents index services by address, so traffic for one service can reach the other. *[read]* `namespace_app.go` `Apply`, `state_store.go` `allocateFromCounter`

Explicit CIDRs that overlap between namespaces are also accepted, with the same effect.

**Fixed by E08-2:** each namespace without a CIDR now receives its own block (a /20 by default), and overlaps are rejected. Namespaces created before the fix keep their CIDR, so existing duplicates remain until they are recreated (E08-4).

## Other findings

All from reading the code.

- If writing the final allocation fails, the address is lost.
- Releasing an address is read-then-delete, not atomic, and errors returning it to the free list are ignored.
- A released address can be reused at once, while clients may still have it in their DNS cache.
- The counter supports only IPv4 and would panic with IPv6.
- `ResourceStore.Put` reads and then writes without comparing revisions, so two simultaneous edits lose one.
- Forced deletion of a namespace leaves its services behind.
- `TargetRoute` is documented as an applicable YAML kind, but `apply` rejects it.
- Some policy fields are dropped when converted for the API (`halfOpenMaxRequests`, `maxConcurrentRequests`), and the service `target` is not returned.

## Proposal

Split the mesh CIDR into blocks, for example one /20 per namespace, assigned automatically. Keep a reverse key per address (address to service), written in the same transaction, so that storage guarantees uniqueness. Hold released addresses for longer than the DNS lifetime. Give every resource a version that the client must send back on update.

## Tasks

- [x] E08-1 Test that reproduces the duplicate address
- [x] E08-2 Automatic, non-overlapping block per namespace; reject overlaps
- [ ] E08-3 Global uniqueness through a reverse key, in one transaction
- [ ] E08-4 A check that finds existing duplicates, and a migration guide
- [ ] E08-5 Waiting period for released addresses
- [ ] E08-6 Version check on all resource updates
- [ ] E08-7 Namespace deletion: refuse or cascade, never orphan
- [ ] E08-8 Round-trip tests from YAML to API to YAML for all kinds; support `TargetRoute` or remove it from the documentation

## Done when

- A test with many namespaces and concurrent creations never yields a duplicate.
- Concurrent edits give a clear conflict to one of the two users.
