# E23. z/OS exploration

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P3 | after 1.0 | exploration | new | 1.0.0, E14 |

## Why it is interesting

Banks, insurers and governments keep core systems on z/OS and connect them to everything else. A mesh that gives the mainframe the same identity and policy model as Windows, Linux and Kubernetes would be rare, and it fits the Omnimesh idea well.

## Why not before 1.0

It needs hardware or a paid environment, specialized knowledge and an organization that wants to test. It should not delay the platforms that can have users sooner.

## Three levels

| Level | How | Effort | Result |
| --- | --- | --- | --- |
| 1. Gateway beside the mainframe | Omnimesh gateway on Linux, near z/OS or inside z/OS Container Extensions. AT-TLS protects the last hop | Small | Mesh services call CICS, IMS, Db2 or MQ, with policy at the gateway |
| 2. Agent on z/OS UNIX | The Go agent compiled with IBM's SDK, configured per application | Medium | Identity per address space, no transparent capture |
| 3. Native integration | Transparent capture, and SAF/RACF identity mapped to SPIFFE | Large, uncertain | Full parity |

Recommendation: start with level 1 only, with a partner. It can use the gateway from [E14](E14-gateways-and-multi-network.md) with little new code.

## What is known

- IBM has a Go SDK for z/OS. The newest version I found in its notes is 1.25 ([release notes](https://www.ibm.com/support/pages/node/6497383)). Omnimesh needs Go 1.27, so levels 2 and 3 would have to wait or lower that requirement.
- z/OS Container Extensions run Linux containers inside z/OS, on z14 or later with z/OS 2.4 or later ([IBM](https://www.ibm.com/support/z-content-solutions/container-extensions/)). They are Linux on the s390x architecture, so Omnimesh would need s390x builds.
- AT-TLS gives TLS to applications without changing them, controlled by policy in the TCP/IP stack ([IBM](https://ibm.com/docs/SSLTBW_2.4.0/com.ibm.zos.v2r4.halx001/transtls.htm)). It is similar in spirit to Omnimesh, and could do the mTLS for level 1.

To find out: whether AT-TLS can work with SPIFFE certificates, how to rotate short-lived certificates in RACF key rings, and whether SPIRE can run there.

## Tasks

- [ ] E23-1 Add linux/s390x to the build matrix (cheap; can be done with E01)
- [ ] E23-2 Find a partner with an environment
- [ ] E23-3 Level 1 prototype: gateway, AT-TLS and one CICS or MQ service
- [ ] E23-4 Short paper with results and a decision to continue or stop

## Done when

A decision exists, based on a prototype and one interested organization.
