# Contributing to Innkeeper

Thank you for your interest. Innkeeper is at an early stage (see [docs/STATUS.md](docs/STATUS.md)).

## What you can do now

- **Report bugs and suggest features** in GitHub issues. Say what you expected, what happened, and how to reproduce it.
- **Discuss the design**: comment on the [development plan](docs/02-development-plan.md) and the [architecture decisions](docs/adr/README.md).
- **Report security problems privately**: see [SECURITY.md](SECURITY.md).

Code contributions from outside the core team will be accepted once the Contributor License Agreement is ready (see [LICENSING.md](LICENSING.md)). Until then, please open an issue instead of a pull request.

## Building from source

You need:

- Linux or macOS, Git and GNU Make;
- Go 1.21 or later (the pinned toolchain, Go 1.27.5, is downloaded automatically) and a C compiler, which `sqlc` needs;
- Node.js 22.18 or later with Corepack;
- PostgreSQL 16, for the control plane and its tests.

Create the development database once. Its user may create databases, because each test gets its own:

```bash
sudo -u postgres psql -c "CREATE ROLE innkeeper_dev LOGIN PASSWORD 'innkeeper_dev' CREATEDB"
```

```bash
sudo -u postgres createdb --owner innkeeper_dev innkeeper_dev
```

Then build and test:

```bash
make tools web-deps
export INNKEEPER_TEST_DATABASE_URL='postgres://innkeeper_dev:innkeeper_dev@localhost:5432/innkeeper_dev?sslmode=disable'
make lint test
make build-webui
```

Without `INNKEEPER_TEST_DATABASE_URL`, the database tests are skipped (in CI they fail instead). Each test has a database of its own, which is a copy of one with all migrations. That one is made once a day, and stays there under a name such as `ik_ready_20270103_…`. The tests of the module for WHMCS need `php` with cURL, and `INNKEEPER_TEST_PHPS="php8.2 php8.4"` runs them with several. `make lint` also checks the shell scripts when [ShellCheck](https://www.shellcheck.net/) is installed; CI always does.

`make package` builds the deb and rpm packages into `dist/`, for the architecture in `ARCH` (`amd64` or `arm64`; by default, the build machine's). To try them on a server, copy them with `packaging/install/install.sh` and run the installer with `--from`; see [Installation](docs/admin/installation.md).

Builds are reproducible: their times come from the last commit, so building a commit twice gives the same packages. `make release-files` builds every file of a release into `dist/release/`, as the release workflow does but unsigned; it needs `make tools-sbom` for the SBOM. [Releases](docs/releases.md) describes the whole process.

The binaries are in `dist/linux_<arch>/`. To run the control plane and the web app with hot reload, use `make dev-core` in one terminal and `make dev-web` in another. On the first run, open the setup link that `make dev-core` logs (or get a new one with `make dev-setup-url`) to create your local administrator with a passkey. After that, open http://localhost:5173.

Some checks need a real system with systemd: the installer, the hosting-account reconciler, the spikes, the browser test and the exit check. The **Server checks** workflow runs them on GitHub's runners; [Testing](docs/testing.md) explains them and how to run them on a test server.

For screens, `make storybook` serves the component catalogue on http://127.0.0.1:6006. New shared components go in `web/packages/ui`, each with stories, which the tests check with axe. The [design system guide](docs/design-system.md) has the rules and the definition of done for screens.

To try a server agent against your local control plane, run `make dev-agent-join` once (it makes a join token and joins an agent whose state lives in `.dev/agent`), then `make dev-agent`. The server appears under **Servers** in the console. Hosting accounts you create then go to this agent: run as yourself, it reports them **Failed** (`NotRoot`) and changes nothing; run as root (`sudo -E make dev-agent`), it creates real Linux users and files under `/home` and `/etc/systemd/system`, so do that only on a throwaway machine. `make dev-core` keeps its key-encryption key in `.dev/core/kek`: if you delete it, also reset the dev database, because the internal CA in it cannot be opened without that key.

## Conventions

The conventions for code, API contracts, design tokens, documentation and commit messages are in [CLAUDE.md](CLAUDE.md#conventions). In short: SPDX licence headers on every file, generated code committed and never edited by hand, Conventional Commits, and tests and docs as part of every change. Commit subjects become the release notes, so write them for the people who read those.
