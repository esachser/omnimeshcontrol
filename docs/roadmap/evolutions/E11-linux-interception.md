# E11. Linux interception and parity

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P1 | 0.4 | M | omnimeshdp, omnimeshcontrol | E01, E04 |

## Where it stands

The data plane redirects outbound TCP with nftables or iptables, recovers the original destination and finds the calling process. Rules change atomically, and the rule generation is fully covered by tests. The control plane **does not compile on Linux** today ([E01](E01-build-ci-and-tests.md)).

## What is incorrect or could be better

- **Finding the process is expensive.** For every connection the agent reads `/proc/net/tcp` and then walks the open files of all processes until it finds the socket. The cost grows with processes and connections. *[read]* `linuxutils/socket_linux.go`
- **The lookup is a race.** A short-lived process can exit first, and then the connection has no identity. *[read]*
- The rules attach only to the host's output path, so traffic from containers with their own network is not captured. This is the base of the work in [E12](E12-kubernetes.md). *[read]*
- Rules stay in place if the agent crashes. Mesh connections then fail until it restarts. That is safe, but needs a service manager and documentation. *[read]*
- Only PowerShell scripts exist for the development environment.
- There is no systemd unit, package or list of supported distributions.

## Proposal

Short term: ask the kernel for one socket with `sock_diag`, in place of reading the whole table. Medium term: an eBPF program at connect time that records process, cgroup and original destination, with nftables as the fallback for older kernels. RFC-REVIEW.md already points in this direction.

## Tasks

- [ ] E11-1 `sock_diag` lookup, with a benchmark against the current one
- [ ] E11-2 eBPF connect hook: prototype and decision RFC
- [ ] E11-3 systemd unit with minimal capabilities (`CAP_NET_ADMIN`, `CAP_SYS_PTRACE`), not full root
- [ ] E11-4 Bash equivalents of the development scripts
- [ ] E11-5 Test matrix: Ubuntu LTS, Debian, RHEL family, SUSE; x64 and arm64
- [ ] E11-6 Coexistence with firewalld, Docker and Podman
- [ ] E11-7 Windows and Linux parity table, generated from tests

## Done when

- The same end-to-end suite passes with Linux and Windows in both roles.
- Connection setup cost stays flat with 5,000 processes on the host.
