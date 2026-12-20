# E21. Releases, API stability, licensing and support

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 (license), P1 (rest) | 0.1 (license), 0.9 (API freeze) | M | all | E01 |

## Where it stands

There are no version tags or releases. Resources are already called `v1`, which promises a stability that does not exist yet.

## Decision 1: license (decided)

**AGPLv3 or later for all components, a contributor license agreement (CLA), and a registered trademark**, decided by the owner on 2026-12-18. This replaces the first decision, GPLv3 or later (2026-12-16). The repositories still carry the GPLv3 text and headers until E21-12 is done.

Why: no company should sell a closed fork of Omnimesh, or offer it as a hosted service, without sharing its changes. The owner keeps the option to relicense later, for example to Apache 2.0, or to offer a dual or commercial license.

What follows from it. This is not legal advice:

- Companies can use Omnimesh internally, also commercially. Whoever distributes a modified version, **or lets users reach a modified version over a network**, must offer its source under the same license (AGPLv3 section 13). Running an unmodified version asks nothing.
- Some companies have rules against AGPL software, so the documentation for evaluators should explain the point above. A commercial license is the answer for those who cannot accept AGPL.
- The license is **"version 3 or later"** (`AGPL-3.0-or-later`). The source headers and README files must say so (E21-12).
- Dependencies must be compatible with AGPLv3. GPLv3 code can be combined with AGPLv3 code. WinDivert and the Go modules still need that review (E21-2).
- **Relicensing needs every copyright holder.** Today the owner is the only author, so the switch from GPLv3 needs nobody else. That stays true only if every external contributor signs the CLA first (E21-13). The CLA must grant the owner the right to relicense contributions, also under other terms.
- **The license protects the code, the trademark protects the name.** A fork can use the code but not call itself Omnimesh (E21-10, E21-15).

## Decision 2: what 1.0 promises

- **Resource API**: rename to `v1beta1` now, freeze as `v1` at 0.9.
- **Agent protocol**: the control plane supports agents of the current and previous minor version.
- **Driver interface**: versioned; the agent supports the current and previous version.
- **Semantic versions**, with one version number for the product and a compatibility matrix.
- **Support**: how long each version receives fixes. A common choice is 12 months per minor version. It depends on the team's capacity, so do not promise it before knowing who will do it.

## Tasks

- [x] E21-1 License decision (GPLv3 on 2026-12-16, changed to AGPLv3 with a CLA on 2026-12-18)
- [ ] E21-2 Third-party license notices, and an AGPLv3 compatibility review of WinDivert and the Go modules
- [ ] E21-3 Versions embedded in binaries, tags and changelog
- [ ] E21-4 Automated release for the three repositories
- [ ] E21-5 `v1beta1`, and a protocol compatibility check in CI (`buf breaking`)
- [ ] E21-6 Deprecation policy
- [ ] E21-7 Upgrade tests between versions, with [E17](E17-installation-and-upgrades.md)
- [ ] E21-8 Code of conduct, governance, issue templates (the contribution guide is E21-14)
- [ ] E21-9 Support policy
- [ ] E21-10 Check that Omnimesh is free to use as a product name, and register the "Omnimesh" trademark at INPI, later USPTO or EUIPO if needed (**owner**)
- [x] E21-11 `GPL-3.0-or-later` notice in the README files and headers in source files (replaced by E21-12)
- [ ] E21-12 Switch to AGPLv3 in omnimeshcontrol, omnimeshdp and OmnimeshCallout: full AGPLv3 text in `LICENSE`, `AGPL-3.0-or-later` in README files and source headers, CI header check updated. One pull request per repository
- [ ] E21-13 Adopt a CLA: individual and company agreements (based on the Apache ICLA and CCLA, or Project Harmony), with the right to relicense; the CLA Assistant bot on the three repositories, required from the first external contribution
- [ ] E21-14 `CONTRIBUTING.md` in each repository: license, CLA, branch names and the pull request flow
- [ ] E21-15 `TRADEMARKS.md`: forks may use the code but not the Omnimesh name or logo

## Done when

- A company's legal and architecture teams find their answers in the repository.
- No external contribution is merged without a signed CLA.
- An incompatible change cannot be merged by accident.
