# E21. Releases, API stability, licensing and support

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 (license), P1 (rest) | 0.1 (license), 0.9 (API freeze) | M | all | E01 |

## Where it stands

There are no version tags or releases. Resources are already called `v1`, which promises a stability that does not exist yet.

## Decision 1: license (decided)

**GPLv3 for all components**, decided by the owner on 2026-12-16. The driver already had the full text. The control plane had a placeholder and the data plane had no license file; both now have the full text.

What follows from it. This is not legal advice:

- Companies can use Omnimesh internally, also commercially. Whoever distributes a modified version must offer its source under the same license.
- Some companies have rules against GPL software, so the documentation for evaluators should explain the point above.
- Dependencies must be compatible with GPLv3. WinDivert and the Go modules still need that review (E21-2).
- The license is **"version 3 or later"** (`GPL-3.0-or-later`), decided by the owner on 2026-12-16. The source headers must say so (E21-11).

## Decision 2: what 1.0 promises

- **Resource API**: rename to `v1beta1` now, freeze as `v1` at 0.9.
- **Agent protocol**: the control plane supports agents of the current and previous minor version.
- **Driver interface**: versioned; the agent supports the current and previous version.
- **Semantic versions**, with one version number for the product and a compatibility matrix.
- **Support**: how long each version receives fixes. A common choice is 12 months per minor version. It depends on the team's capacity, so do not promise it before knowing who will do it.

## Tasks

- [x] E21-1 License decision, and the GPLv3 text in all repositories
- [ ] E21-2 Third-party license notices, and a GPLv3 compatibility review of WinDivert and the Go modules
- [ ] E21-3 Versions embedded in binaries, tags and changelog
- [ ] E21-4 Automated release for the three repositories
- [ ] E21-5 `v1beta1`, and a protocol compatibility check in CI (`buf breaking`)
- [ ] E21-6 Deprecation policy
- [ ] E21-7 Upgrade tests between versions, with [E17](E17-installation-and-upgrades.md)
- [ ] E21-8 Contribution guide, code of conduct, governance, issue templates
- [ ] E21-9 Support policy
- [ ] E21-10 Check that Omnimesh can be used as a product name (**owner**)
- [ ] E21-11 `GPL-3.0-or-later` notice in the README files and headers in source files (README of omnimeshcontrol done)

## Done when

- A company's legal and architecture teams find their answers in the repository.
- An incompatible change cannot be merged by accident.
