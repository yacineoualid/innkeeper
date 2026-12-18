# 0005. Account isolation with cgroups v2 and a namespace cage

- **Status**: Proposed (its six open decisions were taken on 2026-12-18; pending the rest of the spike: the cage on Ubuntu, timings on more CPUs, quotas under SELinux)
- **Date**: 2026-12-06

## Context

Shared hosting needs per-account limits on CPU, memory, disk IO and processes, and a filesystem view where one account cannot see another. Today hosts buy CloudLinux (LVE and CageFS) for this. Innkeeper must provide it on stock Ubuntu 24.04 and AlmaLinux 9 kernels, with no custom kernel module. AlmaLinux runs SELinux in enforcing mode.

## Decision

1. **Account = Linux user** with a UID from a reserved range (default 100000–199999).
2. **Limits = cgroup v2 slice** `user-<uid>.slice`, configured with systemd drop-ins:
   - `CPUQuota` and `CPUWeight`, `MemoryHigh`, `MemoryMax`, `MemorySwapMax`;
   - `IOReadBandwidthMax`, `IOWriteBandwidthMax`, `IOReadIOPSMax`, `IOWriteIOPSMax` per block device;
   - `TasksMax`.
   Everything the account runs is placed in that slice: PHP-FPM pool, app services, cron timers, SSH sessions (through `pam_systemd`), rootless containers (delegated cgroup subtree), builds.
3. **Cage**:
   - services use systemd sandboxing (`ProtectSystem=strict`, `ProtectHome=tmpfs` plus `BindPaths=` for the account's own home, `PrivateTmp=yes`, `ProtectProc=invisible`, `NoNewPrivileges=yes`, restricted capabilities and system calls);
   - interactive shells and SFTP use `ik-cage`, a launcher built on **bubblewrap** that builds the same view: read-only system directories, a synthesized `/etc/passwd` and `/etc/group`, the account's home, private `/tmp`;
   - both refuse the `mknod` and `mknodat` system calls, so accounts cannot create FIFOs that would block the web server ([ADR-0017](0017-web-server-file-access.md)).
4. **Disk quotas**: XFS or ext4 **project quotas** on the filesystem holding account homes (blocks and inodes), so container storage under the home is counted too.
5. **Network**: nftables rules matching the socket's cgroup or UID block direct outbound SMTP and can rate-limit egress.
6. **Visibility**: the agent reads `cpu.stat`, `memory.events`, `io.stat` and `pids.events` per slice and reports usage and limit hits.
7. **SELinux** (AlmaLinux): Innkeeper ships a policy module for its own services and file contexts for account homes; SELinux stays enforcing.

## Spike exit criteria

- Limits hold under a noisy-neighbour benchmark (CPU burn, memory hog, fork bomb, disk writer) on both OSs, while a neighbour's PHP site keeps its response time within 20% of baseline.
- From inside the cage, an account cannot list or read other accounts' homes, see their processes, or read `/etc/shadow`.
- Quotas count container storage.
- SELinux stays enforcing with no denials during the benchmark.
- `mkfifo` fails in every kind of account process: PHP, an application, a cron job, a shell, SFTP and a rootless container.

## Spike preparation (2026-12-15)

The spike is ready: `ik-cage` is written (`internal/cage`), and [`spikes/isolation/run.sh`](../../spikes/isolation/README.md) tests every exit criterion on a test server. In the development container (no systemd, cgroup v1, no quota support) only the cage and rootless podman could be tested. The cage held: no other home, no other account's file, no `/etc/shadow`, a three-user `/etc/passwd`, no other process, a private `/tmp`, and `mkfifo` refused, for both a shell and SFTP. The rest waits for the Ubuntu 24.04 and AlmaLinux 9 servers.

What the preparation found:

- **Rootless containers and the `mknod` refusal conflict.** Rootless podman needs its setuid `newuidmap`, so it cannot run under no_new_privs. systemd implies no_new_privs for `User=` with most sandbox options, and bubblewrap always sets it. Podman's conmon makes a FIFO in the container storage, so podman cannot run under the `mknod` filter. It mounts, so it cannot run under Landlock either, which could otherwise have allowed FIFOs by path. FIFOs can then be refused inside containers only by the container's own seccomp profile. An account that drives podman itself can override that profile (`--security-opt seccomp=unconfined`).
- **A PHP-FPM master per account** is what puts a pool in the account's slice and sandbox. An idle master holds about 30 MiB of private memory, so masters must start on demand and stop when idle. A cold start to the first answered request took 31 to 43 ms. The edge can hold the first request meanwhile ([ADR-0006](0006-edge.md)).
- **`SystemCallFilter=` kills the process by default.** Services need `SystemCallErrorNumber=EPERM`, so that a refused `mknod` fails the call instead.
- **The cage needs the account's runtime directory** (`/run/user/<uid>`), where tools keep state and record its path. It also needs **the account's own cgroup** at `/sys/fs/cgroup`, where runtimes read their memory limit. Both are in `internal/cage`; other accounts' cgroups stay hidden.
- **Subordinate IDs**: the distributions' default range for new users starts at 100000, inside the account range. Innkeeper must give out subordinate ranges itself, from well above (the spike uses 1,000,000,000 upwards), and only to accounts that use containers: 32 bits hold about 50,000 ranges of 65,536 above that base.

Decisions this raises. The owner took all three as recommended on 2026-12-18:

1. **How accounts get containers.** (a) Only through Innkeeper: the agent writes the container units, which start podman without no_new_privs or the `mknod` filter but always give the container Innkeeper's seccomp profile. Accounts get no podman API socket, and podman cannot run in the cage. The FIFO criterion then holds for everything accounts run, except the FIFOs podman itself makes in its storage. (b) Accounts also drive podman themselves, through their own podman service. FIFOs then become possible inside their containers, and every shared reader must stay safe with them, as the edge already is ([ADR-0017](0017-web-server-file-access.md)). Recommended: (a) for the MVP, with (b) later as an opt-in for developer plans. **Decided: (a) for the MVP, (b) later as an opt-in.**
2. **PHP-FPM**: one master per account, started on demand and stopped when idle, as above. The alternative, one shared master per PHP version, would cost less memory, but its pools would run outside the account's sandbox and filter. Recommended: per account, on demand. **Decided: per account, on demand.**
3. **Nested user namespaces in the cage.** bubblewrap's `--disable-userns` would shrink the kernel surface open to accounts. Some tools need nested user namespaces, such as headless Chrome's sandbox. Recommended: allow them in the MVP, and revisit after the external audit. **Decided: allowed in the MVP, revisited after the external audit.**

The threats and known gaps are in the [isolation threat note](../security/threat-note-isolation.md).

## Server checks (2026-12-18)

The spike ran on Ubuntu 24.04 (a GitHub runner) and AlmaLinux 9.9 (a virtual machine with SELinux enforcing) in the server checks ([ADR-0019](0019-server-checks-on-ci-runners.md)). The results are in the [spike's README](../../spikes/isolation/README.md#server-checks-ubuntu-2404-and-almalinux-9-2026-12-18). What they change here:

- **Limits change live**: `daemon-reload` applied a changed drop-in to a running slice on systemd 255 and 252. The memory, fork and disk-bandwidth limits held B's latency; on 2-CPU runners the CPU row is a guide only.
- **Project quotas count container storage**: on Ubuntu, ext4 and XFS stopped a rootless container's writes at the account's quota, as they stopped the account and a subordinate UID. On AlmaLinux the quotas were not measured (below).
- **On Ubuntu 24.04 the cage fails for accounts**: with `kernel.apparmor_restrict_unprivileged_userns=1`, bubblewrap cannot write its UID map. An AppArmor profile that allows user namespaces gets past that; the cage then fails on its mount of `/var/lib/mysql/mysql.sock`, which the account cannot reach where MySQL is installed. On AlmaLinux, without MySQL, the cage held.
- **On AlmaLinux, SELinux confines account processes in ways Innkeeper must choose**: processes that systemd starts from binaries without a program label stay in `init_t`, PHP-FPM runs in `httpd_t` and may not read sites in homes (`user_home_t`), and podman under no_new_privs may not switch to `container_runtime_t`.

Decisions this adds. The owner took all three as recommended on 2026-12-18:

4. **SELinux domain of account processes.** (a) Give account units an explicit context (`SELinuxContext=`), such as `unconfined_service_t`, and rely on the sandbox, the cage and the filters. (b) Write an Innkeeper policy module with a confined domain for account processes. Recommended: (a) for the MVP, with (b) after the external audit. **Decided: (a) for the MVP, (b) after the external audit.**
5. **Web content under SELinux.** (a) Label each site's files for the web server (`httpd_user_content_t`, and `httpd_user_rw_content_t` where the site writes) with `semanage fcontext` when the agent creates them. (b) Turn on booleans such as `httpd_read_user_content` for every home. Recommended: (a), which keeps the rest of each home out of the web server's reach. **Decided: (a).**
6. **The cage on Ubuntu.** Ship an AppArmor profile for bwrap that allows its user namespace, and test it in the server checks. Recommended, as the cage is the only isolation for shells and SFTP. **Decided: yes.** The profile Ubuntu documents (`flags=(unconfined)` with `userns,`) works, attached to `/usr/bin/bwrap` or to the cage's launcher; the cage's database socket mounts need a fix as well. It ships attached to the launcher, `/usr/lib/innkeeper/ik-cage`, in the agent's deb, so that the system's own bubblewrap keeps its behaviour and any profile a newer Ubuntu gives it. The launcher runs only `/usr/bin/bwrap`.

### Decisions 4 and 5 tried (PR #12)

The server checks ran both spikes again on AlmaLinux 9.9 with decisions 4 and 5 applied ([isolation](../../spikes/isolation/README.md#server-checks-with-adr-0005s-selinux-decision-almalinux-9-2026-12-18), [static files](../../spikes/static-files/README.md#apache-in-httpd_t-on-almalinux-with-adr-0005s-labels-pr-12)). Both work, each with one more piece:

- **Decision 4 needs programs that `unconfined_service_t` may start.** systemd starts a unit's program in that domain only if its type is an entry point: `bin_t`, `shell_exec_t` and `usr_t` are; `lib_t` (anything in `/usr/lib`), PHP-FPM's `httpd_exec_t` and podman's `container_runtime_exec_t` are not. So `ik-cage` moves to `/usr/libexec/innkeeper/`, where it is `bin_t`; the agent's rpm ships a policy module with two rules, `(allow unconfined_service_t httpd_exec_t (file (entrypoint)))` and the same for `container_runtime_exec_t`; and app units start an app in a home through a shell or `ik-cage`, never directly. `NoNewPrivileges=yes` needs no rule. With that, the results match Ubuntu's: the same isolation, limits that hold, and project quotas that count container storage under SELinux.
- **Decision 5 needs the `httpd_enable_homedirs` boolean.** With labels alone, Apache in `httpd_t` cannot search the homes on its way to the site and answers 403 to everything. With the boolean too, SELinux by itself refused every attack of the static-file spike, FIFOs included, even with `FollowSymLinks`; the rest of each home stayed out of reach.
- Containers (slice 7 of the P1 plan) need another look: SELinux refused podman's switch from `unconfined_service_t` to `container_runtime_t` (`nosuid_transition`), although containers with Innkeeper's profile ran.

## Consequences

- No extra licence; relies on mature kernel and systemd features.
- Depends on cgroup v2 (the default on both MVP operating systems).
- The cage is weaker than a full VM; the threat model and external audit must cover escapes.

## Alternatives considered

- **CloudLinux**: proven, but a paid licence per server, which is what Innkeeper removes.
- **One container or microVM per account** for everything: strong isolation but much higher memory use per account on dense shared hosting; may be offered later as a premium tier.
