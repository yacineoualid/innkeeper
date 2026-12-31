# Releases

How a release of Innkeeper is made and checked. The decisions behind it are in [ADR-0015](adr/0015-releases-and-supply-chain.md). To install a release, see the [installation guide](admin/installation.md).

## Versions

- Versions follow [Semantic Versioning](https://semver.org/). A release is a tag on a commit of `main`: `v0.1.0`, or `v0.2.0-alpha.1` or `v0.2.0-rc.1` for a pre-release.
- Before 1.0, a minor version (`v0.2.0`) may change the API, the commands and the settings. The release notes say what changed. The data survives: from `v0.1.0` on, every release can be installed over the one before it. What users may count on is in [What "alpha" means](alpha.md).
- `v0.1` and `v0.2` are alphas, and so are the pre-releases `v0.3.0-alpha.N`. **`v0.3.0` is the first beta** ([ADR-0058](adr/0058-the-numbers-the-exit-check-of-p3-and-v0.3.md), decision 19). It has a [list of its own](STATUS.md#what-v030-waits-for) of what has to happen before.
- A pre-release (a tag with `-alpha.N`, `-beta.N` or `-rc.N`) is marked as such on GitHub. The installer's default, the latest release, skips it; install it with `--version v0.2.0-rc.1`.
- What is built from a later commit has a higher version than the release before it, such as `0.1.1-dev.5` for the fifth commit after `v0.1.0` (`scripts/version.sh`). So its packages can be installed over the release's.
- Only the owner pushes release tags. Claude prepares a release and suggests the tag, and never pushes one without the owner's go-ahead.

## Release notes come from commit messages

The release notes list the commits since the previous release, grouped by their [Conventional Commits](https://www.conventionalcommits.org/) type:

| Commit | Section |
|---|---|
| `feat!: …`, or `BREAKING CHANGE:` in the body | Breaking changes |
| `feat: …` | Features |
| `fix: …` | Fixes |
| `perf: …` | Performance |
| `docs: …` | Documentation |
| anything else | Other changes |

A stable release counts from the previous stable release, so `v0.2.0` covers everything since `v0.1.0`, its release candidates included. A pre-release counts from the previous tag of any kind.

Until 1.0, the notes begin with what "alpha" means, or "beta" from `v0.3.0` on. The first release has its commits folded away, as there are hundreds.

A commit that fixes a security problem says so in a line of its own in the body, for people who run a server. It must say what could happen, not how:

```
Security: a stranger could read the names of projects
```

It may run over several lines, up to an empty one. The notes list these first. The release's `release.json` has them too, and by it every installation [tells its administrators](admin/updates.md), so do not forget the line. It names all security fixes so far, as an installation may skip releases.

So write each commit subject for the reader of the release notes. To see the notes for the next release before tagging:

```bash
packaging/release/notes.sh v0.2.0 HEAD
```

## Settings to turn on before the first public release

In the repository's settings on GitHub:

1. **A tag ruleset** for `v*`: restrict creating, updating and deleting matching tags, with only the owner allowed to bypass. Nobody else can then publish a release or move a tag.
2. **Immutable releases**: once published, a release's files and its tag cannot change.
3. **Read-only workflow permissions by default** (Actions, General, Workflow permissions). The release workflow asks for write access only in the job that publishes.
4. **Private vulnerability reporting** (Advanced Security). [SECURITY.md](../SECURITY.md) sends people there; without it they have no private way to report a problem.

## Make a release

1. Check that `main` is green and that `docs/STATUS.md` says what this release contains. The [server checks](testing.md#server-checks) must be green on that commit too: among them are [the exit check](testing.md#the-exit-check) and the upgrade from the last release. CI does not run them for a tag, so start them by hand if the last run is older.
2. Check that the rates of tax are still right: `make check-tax-rates` asks the [Commission's database](https://ec.europa.eu/taxation_customs/tedb/). If it says something else by now, `make tax-rates` writes it down, for a pull request of its own. Look at the tax offices' pages for those of the UK, Switzerland and Norway ([ADR-0046](adr/0046-taxes.md)). Look through the list of countries in which a host cannot simply write bills with a new program, too (`internal/billing/countries.go`, [ADR-0047](adr/0047-invoices-and-the-ledger.md)).
3. Optionally, do a dry run. On the Actions page, open **Release**, choose **Run workflow** on `main`, and wait for it. The `release-dry-run` artefact holds every file and the release notes, but nothing is signed or published.
4. Tag the commit and push the tag:

   ```bash
   git switch main && git pull --ff-only
   ```

   ```bash
   git tag -s v0.1.0 -m "Innkeeper 0.1.0"
   ```

   ```bash
   git push origin v0.1.0
   ```

   `-s` signs the tag with the GPG or SSH key that GitHub knows for your account. Use `-a` if you have none.
5. The **Release** workflow starts. It takes about as long as CI. The release then appears on the Releases page, with its notes.

## What the workflow does

| Job | What it does |
|---|---|
| **Prepare** | Checks that the tag is a version on `main`, and writes the release notes, `release.json` and the SBOM. |
| **CI** | Runs every CI check on the tagged commit and builds the deb and rpm packages, for amd64 and arm64, with the tag's version. |
| **Sign and publish** | Gathers the files, writes `SHA256SUMS`, signs it with Sigstore, checks the signature and creates the release. This is the only job that can write to the repository. |

A release contains:

| File | What |
|---|---|
| `innkeeper_<version>_<arch>.deb`, `innkeeper-agent_<version>_<arch>.deb`, `innkeeper-edge_<version>_<arch>.deb` and the rpm equivalents | The packages for amd64 (x86_64) and arm64 (aarch64) |
| `install.sh` | The installer |
| `setup.example.yaml` | Every setup answer, for `install.sh --config` |
| `innkeeper-whmcs-<version>.zip` | The module for WHMCS, to be unpacked in its folder ([guide](admin/whmcs.md)) |
| `release.json` | What installations are told of the release: what it changes, which security problems it fixes, and the oldest version over which it can be installed (`packaging/release/oldest`) |
| `innkeeper-<version>.spdx.json` | The SBOM: every Go module and npm package the source uses, build-only ones included |
| `SHA256SUMS` | The SHA-256 of every file above |
| `SHA256SUMS.sigstore.json` | The signature of `SHA256SUMS`, with its certificate and transparency log proof |

The packages carry the version from the tag. A pre-release version is written with `~` in package names (`0.2.0~rc.1`), so that the package managers sort it before `0.2.0`. GitHub has no `~` in the names of files, so there it is a dot (`innkeeper_0.2.0.rc.1_amd64.deb`), and `SHA256SUMS` says the same.

`make release-files` builds the same files, without the signature, into `dist/release/`. It needs `make tools-pkg tools-sbom web-deps` first.

## Check a release

With [cosign](https://docs.sigstore.dev/) 3 or later, in a folder with the release's files:

```bash
cosign verify-blob SHA256SUMS --bundle SHA256SUMS.sigstore.json \
  --certificate-identity https://github.com/yacineoualid/innkeeper/.github/workflows/release.yml@refs/tags/v0.1.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

```bash
sha256sum --ignore-missing -c SHA256SUMS
```

The first command proves that this repository's release workflow signed `SHA256SUMS` for the tag `v0.1.0`. The second checks every file you downloaded against it.

### Rebuild it yourself

Builds are reproducible: their times come from the commit, not the clock. On Linux, with Node.js 22 and Corepack, the packages built from a tag should have the same SHA-256 as the release's:

```bash
git switch --detach v0.1.0
```

```bash
make tools-pkg web-deps
```

```bash
make package ARCH=amd64 VERSION=0.1.0
```

```bash
sha256sum dist/*.deb dist/*.rpm
```

Use the version without the `v`. If the checksums differ from the release's `SHA256SUMS`, please open an issue: either the build is not as reproducible as it should be, or the release was not built from that tag.

## If the workflow fails

- **Before the publish job**, nothing was published. Fix the problem on `main`, then delete the tag and push it again on the fixed commit:

  ```bash
  git push --delete origin v0.1.0
  ```

  ```bash
  git tag -d v0.1.0
  ```

- **In the publish job**, Sigstore or GitHub may have been unavailable. Re-run the failed jobs from the run's page. If a draft release was left behind, delete it first on the Releases page.
- **Never reuse a version that was published.** Make a new patch release instead.

## While the repository is private

- **The workflow does not sign the release.** A signature would publish the repository's name, the tag and the commit in Sigstore's public log. The release notes say that the release is unsigned. The first release after the repository is made public should be a pre-release, to try the signing step.
- **The installer cannot download private releases.** Download the release with the GitHub CLI and use the installer's `--from` (see the [installation guide](admin/installation.md#get-the-installer)).

## Later

- SLSA provenance attestations for each package.
- Signed apt and dnf repositories, and the `get.<domain>` address, once the project has a domain.
- Release channels: nightly builds from `main`, and long-term support branches from 1.0.
