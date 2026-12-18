# Testing

Innkeeper's tests come in four layers. The first two run on every pull request. The other two need a real system, so they run in the **server checks** ([ADR-0019](adr/0019-server-checks-on-ci-runners.md)).

| Layer | Where | How to run it |
|---|---|---|
| Unit tests | Go packages, web packages | `make test` |
| Database tests | Go packages that use `storetest` | `make test` with `INNKEEPER_TEST_DATABASE_URL` set ([CONTRIBUTING](../CONTRIBUTING.md)) |
| Real-system tests | `TestRealAccount` in `internal/agent` | as root on a throwaway machine: `sudo INNKEEPER_TEST_SYSTEM=1 go test -run TestRealAccount ./internal/agent` |
| Browser test | `web/e2e` | against an installed Innkeeper; see below |

## Server checks

The **Server checks** workflow (`.github/workflows/server-checks.yml`) installs the packages built from a commit on real systems and checks them:

- **Ubuntu 24.04**, on a GitHub runner;
- **AlmaLinux 9**, in a virtual machine on a runner, with SELinux enforcing.

On each it turns on a firewall first (ufw on Ubuntu, firewalld on AlmaLinux), so that the installer opens its port in it as on a real server. Then it runs the installer twice (an install, then an upgrade), the real-system tests, the browser test, an ACME check of the edge, and the static-file and isolation spikes. The ACME check runs [Pebble](https://github.com/letsencrypt/pebble), Let's Encrypt's test CA, on the server: the installed edge must get a certificate for a test host through a real challenge on port 80 or 443 and serve it over HTTPS, while a host outside its routing table gets none.

It runs on request, every Monday, and after pushes to `main` that change the agent, the installer and packaging, setup, the edge, the spikes or the checks. A run costs about 40 runner minutes, so on a pull request it runs only when the pull request has the **`server-checks`** label: add it to a change that needs a real system, and every push then runs the checks again. To run it by hand on any branch, open **Actions**, then **Server checks**, then **Run workflow**.

### Reading the results

- The run's **summary** has one section per system: the operating system and kernel, the services and how well systemd sandboxes them, and SELinux or AppArmor denials. The spike reports follow. Each report is also printed in its job's log, and a failed AlmaLinux job prints the machine's journal, SELinux denials and serial console there.
- The runners have 2 CPUs, so the spikes' races and latencies are a guide only.
- Each job keeps its files as an artefact for 14 to 30 days:
  - the installer's logs and the journal of the services;
  - the browser test's report, with screenshots and a trace of any test that failed (open it with `pnpm exec playwright show-trace`);
  - the spike reports;
  - for AlmaLinux, the machine's serial console.
- If the AlmaLinux job warns that the runner has no KVM, it checked nothing.

## The browser test

`web/e2e/tests/first-server.spec.ts` is the P0 exit check (plan §11.3) on a freshly installed server. It:

1. creates the first administrator with a passkey (a virtual authenticator in Chromium);
2. saves every step of the setup wizard and finishes it;
3. signs out, then signs in with the passkey;
4. creates a hosting account with limits;
5. runs commands as the account through the installed ik-cage, and checks what it sees: its own home only, a three-line `/etc/passwd`, no `/etc/shadow`, no FIFOs, only the cage's processes;
6. starts a process in the account's slice and changes the limits;
7. removes the account while that process runs.

Its settings come from the environment:

| Variable | Meaning |
|---|---|
| `IK_SETUP_URL` | The setup link that the installer printed. The panel's address is taken from it. |
| `IK_SYSTEM_CHECK` | The command that runs `test/server/account.sh` on the server, such as `sudo /path/to/test/server/account.sh`. Without it, the test checks only what the browser shows. |
| `IK_ACCOUNT_STATE` | The state a new account should reach: `Ready` by default, `Degraded` on a machine without systemd. |
| `IK_EDGE_STATE` | The state the server's edge should show on the Servers page: `Ready` by default, `Failed` where `innkeeper-edge` does not run. |
| `IK_CHROMIUM` | A Chromium to use instead of the one Playwright installs. |

### On a test server

On a disposable server with a checkout and the packages from `make package` (with a `SHA256SUMS` file next to them):

```bash
sudo test/server/server.sh install dist
```

It prints the setup link last. The panel listens on the server's `127.0.0.1:8443`, so on your computer, open a tunnel first:

```bash
ssh -L 8443:localhost:8443 root@SERVER
```

Then run the test from your checkout on your computer, with the path of the checkout on the server in `IK_SYSTEM_CHECK`:

```bash
IK_SETUP_URL='http://localhost:8443/setup#token=…' IK_SYSTEM_CHECK='ssh root@SERVER /root/innkeeper/test/server/account.sh' make e2e
```

The first time, install the browser with `corepack pnpm --filter @innkeeper/e2e exec playwright install chromium`.

Afterwards, `sudo test/server/server.sh report` prints the same summary as the workflow.

### In the development container

Without systemd, accounts end up **Degraded** and `account.sh` cannot run. The browser part still works: build with `make build-webui`, then run `dist/linux_amd64/innkeeper-core` on a fresh database with `--env-file= --public-url http://localhost:8443` and a key file of its own. Store the answers with `innkeeper-core setup-answers --file test/server/setup.yaml`, join an agent run as root, and run the test with `IK_ACCOUNT_STATE=Degraded`, `IK_EDGE_STATE=Failed` and no `IK_SYSTEM_CHECK`.

## The scripts

| Script | Runs on | What it does |
|---|---|---|
| `test/server/server.sh` | the server, as root | `install`, `upgrade`, `report` and `logs` |
| `test/server/account.sh` | the server, as root | checks a hosting account: `present`, `cage`, `start`, `limits`, `absent` |
| `test/server/vm.sh` | the runner | boots the AlmaLinux 9 machine, runs commands in it, copies files and forwards ports |
| `test/server/setup.yaml` | — | the setup answers for the install: a personal server with example names |
