# E19. Enterprise documentation

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | starts 0.1, complete 0.9 | L | new docs site | all |

## Where it stands

The control plane README and the RFCs are detailed, and the data plane has good specifications. They are written for whoever builds Omnimesh. There is nothing for those who install, operate, secure or approve it.

Incorrect today:

| Document | Problem |
| --- | --- |
| Driver `ReadMe.txt` | Template text, incomplete |
| `RFC-REPORT.md` | Says that features are missing that the code now has |
| Control plane `CLAUDE.md` | Describes sidecars, Envoy and xDS, which is not the design |
| RFC-0002 | Embedded etcd, while the code uses an external one |
| Control plane README | Lists circuit breaking, rate limits and outlier detection as enforced; the retry example uses a name that does not work; wrong Go version |
| All six RFCs | Still "Draft", including implemented ones |
| Data plane and control plane licenses | Missing or placeholder; fixed on 2026-12-16 with the GPLv3 text. Changing to AGPLv3 (E21-12) |

## Target structure

One versioned site, from one source:

1. **Start**: what it is, limits, 15 minute tutorial, glossary
2. **Concepts**: identity, capture, tunnel, policy, addresses and DNS
3. **Install**: one guide per platform and size, requirements, ports, offline
4. **Configure**: one page per resource, with complete examples
5. **Operate**: monitoring, backup and restore, upgrade, capacity, certificate rotation, runbooks
6. **Secure**: threat model, hardening, roles, audit, compliance mapping
7. **Troubleshoot**: by symptom, with the `doctor` and `explain` commands
8. **Reference**: API, CLI, configuration, metrics and error codes, **generated from code**
9. **Architecture**: for evaluators, with decision records
10. **Releases**: notes, compatibility matrix, support dates, deprecations

For decision makers: a two page overview, a comparison with other meshes with honest limits, and a proof of concept guide with success criteria.

## Quality rules

- A feature without documentation is not finished.
- Commands in tutorials run in CI.
- Each page shows the version it applies to and who maintains it.
- English first. Portuguese for Start and Install as a second step *(suggestion)*.

## Tasks

- [ ] E19-1 Correct the table above
- [ ] E19-2 Choose the site tool and publish the structure
- [ ] E19-3 Generate the API, CLI, configuration and metrics reference
- [ ] E19-4 Start and Concepts
- [ ] E19-5 Installation guides, delivered with each package
- [ ] E19-6 Operation guides and at least ten runbooks
- [ ] E19-7 Security section, with [E18](E18-enterprise-security.md)
- [ ] E19-8 Reference architectures, with [E20](E20-examples.md)
- [ ] E19-9 Material for evaluators
- [ ] E19-10 Test with three people who have never seen the project

## Done when

- Those three people install, secure and upgrade a mesh without help.
- No page describes something that the released version does not do.
