# 0015. Releases, signatures and the supply chain

- **Status**: Accepted (2026-12-13)
- **Date**: 2026-12-13

## Context

The installer (ADR-0014) downloads packages from the latest GitHub release and checks them against the release's `SHA256SUMS`. But nothing publishes releases yet. Until something does, people install with `--from` and packages from `make package`.

The plan sets these requirements:

- semantic versioning and generated changelogs (§10);
- signed packages, cosign signatures and SBOMs (§5, §9);
- reproducible builds where possible, and a target of SLSA build level 3 (§9);
- packages served from GitHub Releases until there is a domain, then from signed apt and dnf repositories (§3.1);
- the release channels stable, LTS, beta and nightly (§7.26).

These constraints apply:

- **The repository is private for now.** Files in a private repository's releases cannot be downloaded without a GitHub token, so the installer's download only works once the repository is public.
- **Sigstore's transparency log is public.** A keyless signature writes the signing certificate to the log. That certificate names the repository, the workflow, the tag and the commit.
- **Nobody should hold a long-lived signing key.** The team is one person and Claude. A key on a laptop or in a repository secret is a key to steal.
- **Claude does not remember earlier sessions** (CLAUDE.md). The release process must be written down and run by a workflow, not from memory.

## Decision

1. **Versions and tags.**
   - Versions follow Semantic Versioning 2.0. The tag is the only source of the version: `vX.Y.Z`, or `vX.Y.Z-rc.N` (or `-beta.N`) for a pre-release.
   - Before 1.0, a minor version may change anything; the release notes say what changed.
   - A release tag must point to a commit on `main`.
   - **Only the owner pushes release tags.** Claude can prepare a release and say which tag to push, but never pushes a tag without the owner's go-ahead.
   - The owner creates annotated tags, signed with the key GitHub knows for their account where possible. That is the plan's "signed commits for releases".

2. **A release workflow, `.github/workflows/release.yml`, runs on every `v*` tag.** It has three jobs:

   | Job | Permissions | What it does |
   |---|---|---|
   | **Prepare** | read | Checks that the tag is a semantic version on `main`. Writes the release notes and the SBOM. |
   | **CI** | read | Runs the whole of `ci.yml` (through `workflow_call`) on the tagged commit, with the version from the tag. A release passes the same checks as a pull request, and its package jobs build the deb and rpm packages for amd64 and arm64. |
   | **Publish** | write, OIDC token | Gathers the files, writes `SHA256SUMS`, signs it, checks the signature and creates the GitHub release. |

   - The packages released are the ones CI built and checked, not a second build.
   - Only the publish job can write to the repository or ask for an OIDC token. It does not build Innkeeper or run npm or project code: it runs only the release scripts, `sha256sum`, cosign (built from its checksummed Go source) and the `gh` CLI. The jobs that build run third-party code, and they hold read-only tokens.
   - The publish job downloads the other jobs' files with `gh run download`, which is already on GitHub's runners, so the workflow adds no new third-party action. It builds cosign without the Go cache, so a poisoned cache cannot change it.
   - A tag with a pre-release suffix makes a GitHub pre-release. Any other tag, including 0.x versions, makes a normal release, so `releases/latest/download` finds it.
   - **A manual run is a dry run.** Started from the Actions page on any branch, the workflow does everything except signing and publishing, and keeps the files as a workflow artefact for a week.

3. **What a release contains.**
   - `innkeeper_<version>_<arch>.deb`, `innkeeper-agent_<version>_<arch>.deb` and the rpm equivalents, for amd64 and arm64: eight packages.
   - `install.sh` and `setup.example.yaml`.
   - `innkeeper-<version>.spdx.json`, the SBOM.
   - `SHA256SUMS`: the SHA-256 of every file above.
   - `SHA256SUMS.sigstore.json`: the signature of `SHA256SUMS` (see point 4).
   - The release notes (see point 6).

4. **Signatures: keyless Sigstore, one signature over `SHA256SUMS`.**
   - The publish job runs `cosign sign-blob` with the GitHub Actions OIDC token. Sigstore's certificate authority (Fulcio) issues a short-lived certificate for the workflow's identity. The signature is recorded in the public transparency log (Rekor). cosign writes the certificate, signature and log proof into one bundle, `SHA256SUMS.sigstore.json`.
   - Anyone can check a release with cosign 3 or later:

     ```bash
     cosign verify-blob SHA256SUMS --bundle SHA256SUMS.sigstore.json \
       --certificate-identity https://github.com/yacineoualid/innkeeper/.github/workflows/release.yml@refs/tags/v0.1.0 \
       --certificate-oidc-issuer https://token.actions.githubusercontent.com
     sha256sum --ignore-missing -c SHA256SUMS
     ```

   - The identity proves that this repository's release workflow signed the file, for that tag. There is no private key to keep, rotate or lose. A signature made anywhere else would carry another identity, and would be visible in the public log.
   - **The workflow signs only while the repository is public.** Signing a private repository's release would publish its name, tag and commit in the log. While the repository is private, the publish job skips signing and says so in the release notes. The first release after the repository is made public should be a pre-release, to try the signing path.
   - After signing, the job checks the bundle with the same command as above. A release whose signature does not check out is never published.

5. **The SBOM.**
   - syft writes an SPDX 2.3 JSON SBOM of the source tree at the tag. It lists every Go module in `go.sum` and every npm package in `web/pnpm-lock.yaml`.
   - That includes build-only packages such as the test runner. It lists more than the binaries contain, never less.
   - cosign and syft are Go programs pinned in the Makefile and built with `go install`, so the Go checksum database checks their source.

6. **Release notes from Conventional Commits.**
   - `packaging/release/notes.sh` lists the commits since the previous release and groups them: breaking changes, features, fixes, performance, documentation, other changes.
   - A stable release counts from the previous stable release. A pre-release counts from the previous tag of any kind.
   - The notes end with the install command and the verification commands for that version.
   - The GitHub releases page is the changelog. There is no `CHANGELOG.md` to keep in step.

7. **Reproducible builds.**
   - Build times come from the last commit, not the clock: `SOURCE_DATE_EPOCH` in the Makefile, which nFPM honours and which sets the version's build time.
   - With the same Go and pnpm versions (both pinned) and Node.js 22, `make package` on the tagged commit gives packages with the same SHA-256 as the release.
   - Two builds in a row on one machine gave identical packages. A CI job that rebuilds and compares comes later.

8. **The installer checks the signature when it can.**
   - When cosign 3 or later is installed, the installer downloads `SHA256SUMS.sigstore.json` and checks it before it trusts `SHA256SUMS`.
     - With `--version`, it expects exactly that tag's identity.
     - Otherwise it expects the release workflow at any `v*` tag of this repository.
     - A missing or failing signature stops the installer before anything is installed.
   - Without cosign, it says that the checksums prove the files are complete, but not who built them.
   - With `--from DIR`, it checks the packages against `DIR/SHA256SUMS` when that file is there, and checks the signature as above when the bundle is there too.
   - The plan says the script "verifies its own signature". **A script cannot meaningfully check itself:** a changed script would skip its own check. So the installation guide shows how to check `install.sh` with cosign before running it. `curl … | sudo bash` relies on HTTPS to GitHub alone.

9. **Repository settings the owner should turn on before the first public release.**
   - A tag ruleset on `v*`: only the owner can create, move or delete release tags.
   - Immutable releases: once published, a release's files and tag cannot change.

10. **Later.**
    - SLSA provenance attestations, and build level 3 through an isolated, reusable build workflow.
    - Signed apt and dnf repositories, and the `get.<domain>` address, once there is a domain.
    - Release channels:
      - *beta* is the pre-release tags for now;
      - *nightly* comes from `main` once there is somewhere to serve it;
      - *LTS* branches start at 1.0.

## Consequences

- A release is one command for the owner (`git tag -s v0.1.0 && git push origin v0.1.0`). The rest is automatic and takes about as long as CI.
- Anyone can check that a release came from this repository's workflow at a given tag, and every signature is public. Nobody has a signing key to protect.
- While the repository is private:
  - releases are unsigned;
  - the installer cannot download them;
  - installs use `gh release download` and `--from`, which checks `SHA256SUMS`.
- Checking a signature needs cosign 3 or later, which Ubuntu and AlmaLinux do not package. Most people will rely on HTTPS and checksums until the signed apt and dnf repositories exist.
- Commit messages now feed the release notes, so a vague commit message becomes a vague release note.
- Keyless signing depends on Sigstore's public services at release time. If they are down, the release fails and can be run again: a public repository never publishes an unsigned release.
- `ci.yml` can now be called from another workflow. Its jobs must keep working when the event is a tag push.

## Alternatives considered

- **GoReleaser.** It does packages, checksums, signatures, SBOMs and changelogs in one tool. But `make package` already builds the packages with nFPM, GoReleaser's own library. A second build path would drift from the one CI tests, and GoReleaser runs third-party code in the job that signs.
- **A long-lived cosign or GPG key in a repository secret.** Possible, and it needs no public log. But anyone with write access to the workflows could use the secret. A leak would be silent, and rotation would be our job. Keyless signing binds each signature to the workflow and the tag, and makes every signature public. GPG keys come back for apt and dnf repository metadata, which needs them.
- **Sign every file separately.** One signature over `SHA256SUMS` covers every file with one check, which is how most projects do it, and the installer already reads `SHA256SUMS`.
- **GitHub artifact attestations (`actions/attest-build-provenance`).** A good next step for SLSA provenance. It is deferred, not rejected: it needs a new third-party action, and verifying it needs `gh` or cosign on the server, as signatures do.
- **Publish while private, and sign anyway.** Rejected for now: the log would publish details of a private repository. The owner can change this by making the repository public.
- **A `CHANGELOG.md` in the repository.** It would need a commit after every tag, or a release pull request before it. The releases page gives the same history without that step.
