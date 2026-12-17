# E03. Windows driver build, signing and installation

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P0 | 0.1 (build), 0.4 (signing) | L | OmnimeshCallout | E02 |

## Where it stands

The project file has Debug and Release for x64 and ARM64. The only local output is Debug x64. There is no production signature.

## What is incorrect or missing

- **Only Debug x64 is fully configured.** The other three configurations lack the `NDIS630` definition and the link inputs `fwpkclnt.lib`, `ndis.lib`, `wdmsec.lib` and `uuid.lib`. They very likely do not link. *[read]*
- I tried to build all four on a scratch copy and none built, for a different reason: the installed driver kit (10.0.26100.0) has no build task for this Visual Studio version (18). So the point above is **not confirmed by a build**. *[ran]* It also shows that the required toolchain needs to be documented.
- The INF still has template values (manufacturer, class, hardware id) and describes a Plug and Play device, while the driver is not one. It does not declare the dependency on the Base Filtering Engine. *[read]*
- There is no signing process, installer or service registration.

## Why signing needs an early start

Microsoft is ending default trust for drivers signed through the old cross-signed program, starting in evaluation mode with the April 2026 updates for Windows 11 24H2, 25H2, 26H1 and Windows Server 2025. The supported path is the Hardware Dev Center with WHCP certification ([Microsoft announcement](https://techcommunity.microsoft.com/blog/windows-itpro-blog/advancing-windows-driver-security-removing-trust-for-the-cross-signed-driver-pro/4504818), [Windows driver policy](https://support.microsoft.com/windows/the-windows-driver-policy-ecd2a78c-750c-415d-93f2-e37302ce0443)). Attestation signing exists, but Microsoft describes it as limited and aimed at Windows client. Servers are the main target here, so **plan for WHCP**.

Opening the account and getting certified depend on third parties, and that calendar time cannot be shortened with code. The exact certificate requirement has to be confirmed in the current Hardware Dev Center documentation. I did not confirm it.

## Proposal

Replace the Plug and Play INF with a primitive driver package or direct service registration, build with a pinned kit, test-sign builds in CI and submit release builds to the Hardware Dev Center. Keep WinDivert as the documented fallback until the signed driver ships.

## Tasks

- [ ] E03-1 Move shared settings to the common property group, so that all four configurations match
- [ ] E03-2 Pin the toolchain (WDK NuGet package or a build image) and document it
- [ ] E03-3 Replace the INF, validate it with InfVerif, declare the BFE dependency
- [ ] E03-4 CI build with test signing; keep symbols
- [ ] E03-5 Open the Hardware Dev Center account (**owner decision: which legal entity**)
- [ ] E03-6 Run the HLK tests on Windows Server 2022, Windows Server 2025 and Windows 11
- [ ] E03-7 Submit for the WHCP signature and automate the submission
- [ ] E03-8 Decide on ARM64 for 1.0 (recommendation: build it now, support it after 1.0)

## Done when

- The same commit gives the same signed package from CI.
- The driver installs and loads on a clean Windows Server 2025 with Secure Boot and memory integrity on, without test mode.
- Uninstalling leaves no service, filter or file.
