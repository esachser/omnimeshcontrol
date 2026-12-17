# E17. Installation, packaging and upgrades

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | 0.4 | L | all | E01, E03, E05 |

## Where it stands

Installing means cloning three repositories, building them, running PowerShell scripts for etcd, SPIRE and CoreDNS, and editing a JSON file. There are no versions, packages or services. `prep-env-windows.ps1` contains a path from a personal machine. *[read]*

A company cannot evaluate the project in that form. This evolution is the difference between a good prototype and a product.

## Target

| Platform | Package | Service |
| --- | --- | --- |
| Windows Server and Windows 11 | Signed MSI with agent and driver; silent install; winget | Windows Service |
| Linux | `deb` and `rpm` from a signed repository; container image | systemd |
| macOS | Signed and notarized `pkg` | launchd |
| Kubernetes | Helm chart | DaemonSet and Deployment |
| Offline networks | One bundle with everything, and checksums | as above |

For comparison, Buoyant Enterprise for Linkerd installs its Windows driver and service with one MSI ([documentation](https://docs.buoyant.io/buoyant-enterprise-linkerd/latest/guides/installing-windows-mesh-expansion/)). That is the level customers will expect.

## Design points

- **Three sizes**: *evaluate* (one command, one machine), *standard* (three control plane instances, PostgreSQL), *large* (several regions).
- **Safe enrolment**: a node joins with a single-use, short-lived token. No shared secrets in files.
- **Installing does not capture traffic.** Capture is turned on per subnet afterwards, so that installing is never the risky step.
- **Configuration**: one documented file with schema validation, and environment variables that override it. Today the control plane uses only variables and the agent uses JSON.
- **Upgrades**: control plane first, agents after, with one minor version of difference supported. Driver and agent upgrade separately. A driver upgrade without reboot is a goal still to be proven.
- **Removal** restores the network exactly as it was.

## Tasks

- [ ] E17-1 Configuration file with schema for the control plane, aligned with the agent
- [ ] E17-2 Windows Service and signed MSI
- [ ] E17-3 `deb` and `rpm` packages, and a repository
- [ ] E17-4 Evaluation mode: one command, test identity, clearly marked as not for production
- [ ] E17-5 Node enrolment with tokens
- [ ] E17-6 Staged capture: observe, then enforce
- [ ] E17-7 Upgrade and rollback tests from the previous version, in CI
- [ ] E17-8 Offline bundle
- [ ] E17-9 Ansible, Terraform and PowerShell DSC examples; Group Policy and Intune guidance
- [ ] E17-10 Remove personal paths and machine assumptions from scripts

## Done when

- A new user has two services talking with mTLS in 15 minutes, on clean machines, following only the documentation.
- 100 nodes are installed by automation without interaction.
- Upgrade and rollback keep existing connections, or the documentation states the interruption.
