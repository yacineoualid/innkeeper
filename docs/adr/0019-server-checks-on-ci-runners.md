# 0019. Server checks on GitHub's runners

- **Status**: Accepted (2026-12-24)
- **Date**: 2026-12-18

## Context

Much of Innkeeper only shows how it behaves on a real system: the systemd units, cgroup v2 slices and `daemon-reload`, `useradd` with SELinux labels, quotas, and the installer's package-manager paths. The development container has none of these. It has no systemd, it uses the cgroup v1 hybrid, and its kernel has no quota support.

So P0's exit check and four spikes wait for two test servers (Ubuntu 24.04 and AlmaLinux 9), which have not been ordered yet. Checks run by hand on those servers would also not run again after later changes.

The plan asks for reconciler integration tests in real virtual machines or system containers for every supported OS, and for end-to-end tests with Playwright (§10, ADR-0008). It notes that GitHub's Ubuntu runners are full virtual machines with root and systemd (§11.1).

## Decision

1. **A workflow, `server-checks.yml`**, builds the packages from the commit and checks them on real systems:
   - **Ubuntu 24.04**: a GitHub runner itself. It is a virtual machine with systemd as PID 1, cgroup v2 and root. *Since 2026-12-24 it is a virtual machine on a runner too, from Ubuntu's cloud image: some runners have a program of GitHub's on port 443, which the edge needs. It is also a new server then, and can be restarted.*
   - **AlmaLinux 9**: a virtual machine started with QEMU and KVM on a runner, from AlmaLinux's GenericCloud image. The image is checked against the `CHECKSUM` file published next to it. SELinux stays enforcing, as shipped.
2. **On each system** it runs:
   - the installer: its preflight checks, an install from the built packages with the answers in `test/server/setup.yaml`, a check that the services run, then a second run as an upgrade;
   - the agent's real-system test (`TestRealAccount`), as root;
   - **the P0 exit check in a browser**, with Playwright and a virtual passkey. It creates the first administrator, saves every step of the wizard and finishes it, then signs out and in again. It then creates a hosting account, changes its limits while a process runs in the account's slice, and removes the account. At each step, `test/server/account.sh` checks the server: the user, group and home, the drop-in, what systemd read from it, and the limits in force in the cgroup;
   - the static-file spike (ADR-0017) and the isolation spike (ADR-0005). Their reports go into the run's summary.
3. **The steps are scripts**, so they also work by hand on a real test server: `test/server/server.sh` runs on the server, `vm.sh` manages the virtual machine, and `account.sh` checks an account.
4. **When**: on request, every Monday, after pushes to `main` that change what the checks cover (the agent, the installer and packaging, setup, the edge, the spikes, the checks themselves), and on a pull request that changes them and has the `server-checks` label. Not on every pull request: a run takes about 40 runner minutes, more than CI. On 2026-12-18, runs on every such pull request used up the account's included minutes for the month, and GitHub stopped starting jobs; since then a pull request gets them only when asked.
5. **The browser test** lives in `web/e2e` (`@innkeeper/e2e`), with `@playwright/test` pinned. It never runs in `pnpm test`.

## Consequences

- P0's exit check and the Ubuntu and AlmaLinux runs of two spikes no longer wait for test servers, and they run again after each change that could break them.
- Real servers are still needed for what runners cannot do:
  - a public IPv4 address with inbound ports 80 and 443, for the edge spike with Let's Encrypt's staging service and sslip.io names;
  - two machines on a real network, for moving a site between origins;
  - soaks of several hours;
  - other kernels and hosting providers;
  - real cPanel archives (ADR-0018).
- **A runner is not a fresh server.** It comes with many packages installed (PostgreSQL, Apache, NGINX, Docker and more) and runs a cloud kernel. This repository's runners have 2 CPUs and 7.7 GiB. The AlmaLinux machine is fresh but runs nested, on 2 CPUs. Timings and races are a guide only: on 2 CPUs the static-file spike's races found nothing, even where the 4-CPU development container leaked, and two runs of the noisy-neighbour test differed widely. The final P0 check on a fresh VPS stays, but becomes a short confirmation.
- **Cost.** While the repository is private, the minutes count against the account's allowance (2,000 a month on GitHub Free). A full run took 17.5 minutes of runner time across its five jobs (billed as 19, as each job rounds up): build 2, Ubuntu 2, static-file spike 2.5, isolation spike 4.5 and AlmaLinux 7. Public repositories run for free.
- **Results come back through the run.** Its summary and job log hold every report. Artefacts are kept as well; they are served from a storage host that the development environment's network does not allow, so the reports are also printed into the log.
- **KVM.** This repository's runners have `/dev/kvm`. If one does not, the AlmaLinux job says so in a warning and the summary, and checks nothing. This is not a failure, so watch for the warning.
- **The image follows AlmaLinux 9's latest minor release**, as new installs do. The summary records which image was used.
- **The spike jobs are temporary.** Once ADR-0005 and ADR-0017 are accepted, they can be removed or run monthly.
- Two bugs found while writing the checks were fixed with them. After signing out and in again, the console sent people back to the sign-in page. Removing an account failed for good while any of its processes ran, because `userdel` refuses such a user.
- **The first runs (2026-12-18)** passed the P0 exit check on both systems and gave ADR-0005 and ADR-0017 most of their missing results. On AlmaLinux the isolation spike first failed in its own setup: under SELinux, PID 1 may not use files that root makes in `/var/tmp`, and the denial is not logged. The spike now checks for this before it starts.

## Alternatives considered

- **Wait for the test servers.** P0 stays blocked, the checks stay manual, and nothing runs them again later.
- **Self-hosted runners on the test servers** (plan §11.1). They still need the servers. Runs would also leave state behind on them, and pull requests from forks must never run on them. They stay an option for what hosted runners cannot do.
- **Incus system containers** (plan §10). Containers share the runner's kernel, so AlmaLinux would run without its own SELinux policy. Incus virtual machines need KVM as well, and add a tool that QEMU alone does not need.
- **Docker containers with systemd.** They do not get real cgroup delegation or SELinux, so they test a different system from the one people install on.
