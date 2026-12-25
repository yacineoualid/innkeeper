# Threat note: releases and the supply chain

This note covers how releases are built, signed, published and checked: the release workflow (`.github/workflows/release.yml`), the scripts in `packaging/release/`, and the installer's checks of what it downloads ([ADR-0015](../adr/0015-releases-and-supply-chain.md)). The installer's other duties are in the [setup threat note](threat-note-setup.md).

It is listed for the external security audit.

## Assets

- **The packages people install as root**, and the installer that installs them.
- **The right to publish a release**: a release tag and the release workflow's write access.
- **The release workflow's signing identity**: whatever it signs passes the installer's signature check.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| A package is changed after it is built, on GitHub or on the way to the server | Downloads use HTTPS only. Every package is checked against `SHA256SUMS`, and `SHA256SUMS` against its Sigstore signature: by the Innkeeper that is installed already ([updates](threat-note-updates.md)), or by cosign 3 or later. A missing or wrong signature stops the installer before anything is installed | `TestPackageChecks`, `TestAssemble` |
| Someone signs their own files as Innkeeper's | The installer accepts only a certificate for this repository's `release.yml` at a `v*` tag (exactly the tag, with `--version`), issued through GitHub's OIDC issuer. Other workflows of the repository, such as CI, do not match | `TestPackageChecks`; identity pattern checked against other repositories, workflows, branches and tags |
| A signing key is stolen | There is none: Fulcio issues a short-lived certificate for each run. Every signature is recorded in Sigstore's public log, where a signature made outside the workflow would show | By design |
| A malicious npm or Go dependency, run during the build, tampers with the release or signs something | The jobs that build hold read-only tokens and cannot ask for an OIDC token. The publish job does not build Innkeeper or run npm or project code; it builds cosign from checksummed Go modules, without the Go cache | Workflow review; actionlint |
| A tag on another branch, or a malformed tag, publishes a release | The prepare job refuses a tag that is not a semantic version or whose commit is not on `main` | Workflow review |
| Someone with write access pushes a release tag | A tag ruleset (a repository setting) limits `v*` tags to the owner. Immutable releases stop files or tags from changing after publication | Repository settings, [releases guide](../releases.md) |
| A third-party GitHub Action is replaced | Actions are pinned by commit SHA and updated by Dependabot. The release workflow adds no new action: it downloads artefacts with the `gh` CLI | Workflow review |
| The release is not what the source says | Builds are reproducible: anyone can rebuild a tag and compare checksums. The SBOM lists every dependency | Two builds compared locally |
| A private repository's details leak | Releases of a private repository are not signed, so nothing about it goes to the public log | Workflow review |

## Known gaps (accepted for now)

- A first installation checks signatures only when cosign 3 or later is installed, which Ubuntu and AlmaLinux do not package. Without it, `SHA256SUMS` comes from the same release as the packages: it guards against corrupted downloads, not against a compromised release. Signed apt and dnf repositories close this gap once there is a domain.
- `curl … | sudo bash` trusts GitHub's HTTPS alone: a script cannot meaningfully check itself. The installation guide shows how to check `install.sh` first.
- Without `--version`, an older signed release passes the check too, so someone who controls the download could serve an older release. `--version` pins the tag.
- There is no SLSA provenance yet, and CI's build jobs run on shared runners with third-party code.
- Signing has not run yet: the repository is private. The first public release should be a pre-release.
- The publish job's `gh run download` of artefacts from the same run has not run yet either; the first tag checks it.
- Reproducibility has been checked on one machine only. A CI job that rebuilds and compares comes later.
