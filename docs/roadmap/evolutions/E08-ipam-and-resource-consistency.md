# E08. Address management and resource consistency

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | 0.1 (allocation), 0.3 (rest) | M | omnimeshcontrol | E01 |

> Public version. Details of open security work are kept private until they are fixed.

## Where it stands

Every service receives an address from the CIDR of its namespace. For now, give every namespace its own CIDR that does not overlap any other.

## Proposal

Automatic, non-overlapping blocks per namespace, uniqueness guaranteed by storage, and a version on every resource to detect conflicting edits.

## Tasks

- [ ] E08-1 Allocation tests across namespaces
- [ ] E08-2 Automatic block per namespace
- [ ] E08-3 Global uniqueness in one transaction
- [ ] E08-4 Check and migration guide for existing installations
- [ ] E08-5 Waiting period for released addresses
- [ ] E08-6 Version check on resource updates
- [ ] E08-7 Namespace deletion rules
- [ ] E08-8 Round-trip tests from YAML to API to YAML; `TargetRoute` support

## Done when

- Concurrent creations in many namespaces always yield unique addresses.
- Concurrent edits give a clear conflict to one of the two users.
