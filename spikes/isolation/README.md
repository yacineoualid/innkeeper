# Spike: account isolation

The question, from [ADR-0005](../../docs/adr/0005-account-isolation.md): can stock Ubuntu 24.04 and AlmaLinux 9 isolate hosting accounts from each other without CloudLinux? The exit criteria are:

- limits hold under a noisy neighbour (CPU burn, memory hog, fork bomb, disk writer), while the neighbour's PHP site keeps its response time within 20% of baseline;
- from inside the cage, an account cannot list or read other homes, see other processes, or read `/etc/shadow`;
- project quotas count container storage;
- SELinux stays enforcing with no denials;
- `mkfifo` fails in every kind of account process: PHP, an app, a cron job, a shell, SFTP and a rootless container ([ADR-0017](../../docs/adr/0017-web-server-file-access.md)).

## What is here

- `internal/cage` and `cmd/ik-cage` (in the main tree): ik-cage, the launcher for shells and SFTP. It builds the bubblewrap command line and the seccomp filter that refuses `mknod` and `mknodat`, and runs bubblewrap. This is product code, installed by the agent package with its AppArmor profile; the spike tests it. Its threats are in the [isolation threat note](../../docs/security/threat-note-isolation.md).
- `iktest/`: a helper that `run.sh` builds once, statically, and runs as the accounts:
  - `cage`: runs a command in the account's cage, as ik-cage will;
  - `inside`: prints what the process can see and do (other homes, another account's file, `/etc/shadow`, `/etc/passwd`, other users' processes, the host's `/tmp`, `mkfifo`, its seccomp and no_new_privs state);
  - `noise cpu|mem|fork|disk`: one kind of noisy neighbour;
  - `probe`: times FastCGI requests to a PHP-FPM socket and prints p50, p95, p99;
  - `slice`: prints the counters of an account's slice that show limits being hit;
  - `fill`: writes a file until done or refused, for the quota tests;
  - `filter` and `landlock`: run a command under the cage's `mknod` filter, or under a Landlock rule that refuses FIFOs except beneath given directories. Used for the local container results below.
- `run.sh`: the whole spike, for the test servers.

## Running it

On a disposable test server with systemd and cgroup v2, as root:

```bash
spikes/isolation/run.sh deps
```

```bash
spikes/isolation/run.sh >report.md
```

`deps` installs bubblewrap, PHP-FPM, podman, crun, the quota tools, xfsprogs and the SFTP server with apt or dnf. The run takes about six minutes. It creates the users `ik-spike-a` (the noisy neighbour, A) and `ik-spike-b` (the neighbour with a PHP site, B), with UIDs 199981 and 199982, then removes them with everything else it made. `KEEP=1` keeps the work directory. On a server without Go, build iktest elsewhere and pass it in `IKTEST`:

```bash
GOTOOLCHAIN=go1.27.5 CGO_ENABLED=0 go build -o iktest ./spikes/isolation/iktest
```

`PROBE_SECONDS` (default 20) sets the length of each latency probe, and `CPU_A` (default 100) sets A's `CPUQuota` in percent.

## What it measures

- **Isolation**: one row per kind of process A runs, each running `iktest inside`:
  - a plain process as A (the control: everything should fail);
  - B's PHP-FPM pool checking A, through a PHP page that also tries `posix_mkfifo`;
  - an app (a transient service in the service sandbox);
  - a cron job (a transient timer with the same sandbox);
  - a shell and SFTP through ik-cage;
  - rootless podman, in the variants listed under "Containers" below.

  Homes are `0711` and the secrets `0644` on purpose, weaker than Innkeeper's `0750`, so that the table shows what the sandbox and the cage hide by themselves. On Ubuntu, if AppArmor refuses bubblewrap its user namespace, the cage rows run again with a profile that allows it.
- **Noisy neighbour**: B's page (2,000 SHA-256 rounds and an `fsync`) probed over FastCGI while A burns CPU, fills memory again and again, forks until refused, or writes to disk. A's slice has the agent's drop-in plus disk limits. Two control rows run the CPU and disk noise in a slice with no limits, to show that the probe notices. The report gives p50 and p95 against the baseline and the counters of A's slice. It also checks whether `daemon-reload` applies a changed drop-in to a running slice, as the agent relies on.
- **PHP-FPM**: B's pool has its own master, in B's slice and sandbox. The report gives its memory and the time from a cold start to the first answered request.
- **Quotas**: ext4 and XFS test file systems, loop-mounted with project quotas and a 64 MiB limit on A's directory. Three writers: A itself; a subordinate UID (as a container process is on the host), then A; and a rootless container writing as its UID 1000, with podman's storage on the quota.
- **SELinux**: the mode before and after, the labels `useradd` gave the homes, and every denial logged during the run. If B's PHP-FPM does not answer in its default domain, the run goes on with it unconfined and says so.

## Results

### Development container, 2026-12-15

Ubuntu 24.04.5 in a Firecracker VM, kernel 6.18, 4 CPUs. There is no systemd, cgroups are the v1 hybrid, and the kernel has no `CONFIG_QUOTA`. So limits, the systemd sandbox, quotas, SELinux and AppArmor were **not tested** here. `run.sh` itself ran end to end with stand-ins for `systemd-run` and `systemctl` that run each unit as its user and ignore its sandbox. This checks the script's logic and the parts that do not depend on systemd.

**The cage.** A checked against B, as a plain process and through ik-cage:

| Process | Homes | Other home | Other's file | /etc/shadow | passwd | Processes | /tmp | mkfifo | Seccomp, NNP |
|---|---|---|---|---|---|---|---|---|---|
| Plain process (control) | FAIL | ok | FAIL | ok | FAIL | FAIL | FAIL | FAIL | 0, 0 |
| Shell (ik-cage) | ok | ok | ok | ok | ok | ok | ok | ok | 2, 1 |
| SFTP (ik-cage) | ok | ok | ok | ok | ok | ok | ok | n/a | 2, 1 |

The plain process sees `/home` with 5 entries, 60 users in `/etc/passwd`, about 90 processes of other users and the host's `/tmp`, and can make a FIFO. In the cage, `/home` holds only A's home, `/etc/passwd` has 3 users (root, A, nobody), 2 processes are visible, `/tmp` is private, `mkfifo` gets `EPERM`, and `/etc` shows 33 entries. Over SFTP, uploads to the home work, and fetching B's file or `/etc/shadow` fails. The SFTP protocol has no operation that makes a FIFO.

**Containers.** Rootless podman 4.9.3 with crun 1.14.1 and the kernel's overlay file system, run here with this container's v1 cgroups hidden from crun:

| How podman runs | Result |
|---|---|
| Podman's default seccomp profile | runs; a FIFO **can** be made inside |
| Innkeeper's profile (podman's default plus `mknod` and `mknodat` refused), with `--security-opt` or as the default in `containers.conf` | runs; `mkfifo` refused (`EPERM`) |
| That default, overridden by the account with `--security-opt seccomp=unconfined` | runs; a FIFO **can** be made |
| Under no_new_privs (which systemd implies for `User=` with most sandbox options, and which bubblewrap always sets) | fails: `newuidmap` cannot write the UID map |
| Under the `mknod` filter, set by root so that no_new_privs is not needed | fails: podman's conmon makes a FIFO (`userdata/ctl`) in the container storage, in the home |
| Under a Landlock rule that allows FIFOs only in podman's storage and runtime directory | fails: Landlock refuses every `mount`, which rootless podman needs |
| Started in ik-cage | fails (no_new_privs, the filter, and no `/etc/subuid` in the cage) |
| From ik-cage, through the account's podman API service (run without the `mknod` filter, with Innkeeper's profile as its default) | runs; `mkfifo` refused |

**The probe can see contention.** B's page alone: p50 1.8 ms, p95 3.0 ms. With A running 8 CPU-bound workers on the 4 CPUs and no limits: p50 2.18 ms (+21%), p95 6.07 ms (about twice). With no limits, a disk writer raised p50 by about 50% and p95 by about 115%.

**One PHP-FPM master per account** (PHP 8.3.6):

- With 4 static workers, the master is 34 MiB RSS and 21 MiB private memory; each worker is 12 MiB RSS but under 1 MiB private.
- An idle master with `pm = ondemand` (no workers) holds about 31 MiB of private memory, 29 MiB without opcache. A thousand accounts with a master each running would hold about 30 GiB.
- From starting the master to the first answered request: 31 to 43 ms.

### Server checks: Ubuntu 24.04 and AlmaLinux 9, 2026-12-18

Run by the server checks ([ADR-0019](../../docs/adr/0019-server-checks-on-ci-runners.md), [testing](../../docs/testing.md)) with systemd as PID 1 and cgroup v2. The full reports are in each run's summary and job log.

- **Ubuntu 24.04.5** on a GitHub runner: kernel 7.0.0-1020-azure, 2 CPUs, 7.7 GiB, systemd 255, bubblewrap 0.9.0, PHP 8.3.6, podman 4.9.3, AppArmor with `kernel.apparmor_restrict_unprivileged_userns=1`.
- **AlmaLinux 9.9** in a virtual machine on a runner: kernel 5.14.0-741.27.1.el9_9, 2 CPUs, 3.8 GiB, systemd 252, bubblewrap 0.6.3, PHP 8.3.37, podman 5.8.2, **SELinux enforcing**.

The first AlmaLinux runs failed in the spike itself: under SELinux, PID 1 may not use files that root makes in `/var/tmp` (`user_tmp_t`), and the denial is not logged. `run.sh` now checks this first, gives its work directory a type PID 1 can use (`init_var_run_t` on AlmaLinux), and hands systemd files rather than pipes.

**Isolation.** Rows that are the same on both systems are merged.

| Process | Ubuntu 24.04 | AlmaLinux 9 |
|---|---|---|
| Account process, no cage (control) | sees the other home's listing, the other's file, all users, all processes, the host's `/tmp`; makes a FIFO | the same, except that SELinux refuses the other's file and the FIFO: the process ran in `init_t` (below) |
| PHP-FPM pool (B, checking A) | isolated except `/etc/passwd`; `mkfifo` refused by the filter and in PHP | **no result**: PHP-FPM runs in `httpd_t` and may not read B's files (`user_home_t`); every request got 403 |
| App service, cron job (timer) | isolated except `/etc/passwd`; `mkfifo` refused (`EPERM`) | the same |
| Shell and SFTP (ik-cage) | **fail**: without an AppArmor profile, `bwrap: setting up uid map: Permission denied`; with one, the cage's mount of `/var/lib/mysql/mysql.sock`, which the account cannot reach (finding 8) | **isolated**: one home, 3 users, 2 processes, a private `/tmp`, `mkfifo` refused; SFTP uploads work |
| Container, podman's default profile; the account overriding Innkeeper's (`seccomp=unconfined`) | a FIFO can be made | the same |
| Container with Innkeeper's profile (`--security-opt`, or the default in `containers.conf`) | isolated; `mkfifo` refused | the same |
| Container started in ik-cage | fails (the cage fails) | fails: no subordinate IDs in the cage |
| Container through the account's podman service | fails: the service cannot bind its socket | fails: the service did not start |
| Container under NoNewPrivileges, the `mknod` filter or Landlock | fail, as in the development container | fail; SELinux also refuses podman's switch to `container_runtime_t` under no_new_privs (`nnp_transition`) |

**Noisy neighbour** (Ubuntu only: on AlmaLinux B's page answered 403). B's page alone: p50 2.16 ms, p95 2.76 ms.

| Noise from A | p50 vs alone | p95 vs alone | A's slice |
|---|---|---|---|
| CPU burn (A limited to one CPU of two) | +20% | +139% | throttled 250 times |
| CPU burn, no limits (control) | +80% | +124% | |
| Memory hog | +11% | +7% | `memory.high` 2,416 times, no OOM kill |
| Fork bomb | +12% | +9% | 194 processes, 2,418 forks refused |
| Disk writer (A at 20 MB/s) | +10% | +1,773% | 480 MiB written |
| Disk writer, no limits (control) | +4,516% | +5,268% | 3,216 MiB written |

Two runs of the same commit differed widely (the CPU burn's p50 was +54% in the other), so on 2-CPU runners these are a guide only. The limits are clearly doing their work against memory, forks and disk bandwidth; the CPU row needs the test servers.

**Limits change live.** On both systems, `daemon-reload` after a changed drop-in applied the new `TasksMax` to the running slice. The browser test of the server checks shows the same for CPU, memory and processes on the agent's own path ([testing](../../docs/testing.md)).

**PHP-FPM** with 4 static workers: the whole pool's `memory.current` was 18 MiB on Ubuntu and 8 MiB on AlmaLinux; the master's private memory 2 MiB. A cold start to the first answer took 76 to 90 ms on Ubuntu and 58 to 61 ms on AlmaLinux.

**Project quotas.** On Ubuntu, ext4 and XFS stopped A at 63 to 64 MiB, and counted a subordinate UID's 40 MiB against A. **They count container storage too**: a rootless container writing as its UID 1000, with podman's storage on the quota, stopped at 58 MiB on both, the image taking the rest. On AlmaLinux nothing was measured: A's writer ran in `init_t`, which SELinux does not let create files on the test file systems.

**SELinux on AlmaLinux** stayed enforcing. 15,882 denials were logged during the run:

- 15,868: `php-fpm` in `httpd_t` reading `user_home_t` files, B's site;
- `init_t` creating or reading files and a FIFO in homes and on the test file systems: account processes started by systemd from a binary not labelled as a program (here `/usr/local/lib`, `lib_t`) stay in `init_t`;
- `nnp_transition` to `container_runtime_t`, for podman under no_new_privs;
- one `init_t` write to `user_tmp_t`: the spike's own work directory, before it was relabelled.

`useradd` gave homes `user_home_dir_t` and their files `user_home_t`.

**The cage on Ubuntu, fixed (PR #10).** With the cage's database sockets fixed and the AppArmor profile that Ubuntu documents, the shell and SFTP rows passed every check on Ubuntu as on AlmaLinux: one home, 3 users, other processes hidden, a private `/tmp`, `mkfifo` refused, seccomp and no_new_privs set. Containers in the cage still fail on both systems, as podman cannot run there (finding 1). The browser test of the server checks also runs commands as an account through the installed `/usr/lib/innkeeper/ik-cage`, with its profile loaded on Ubuntu, and passes on both systems.

### Server checks with ADR-0005's SELinux decision: AlmaLinux 9, 2026-12-18

PR #12 ran the spike again on AlmaLinux 9.9 with decision 4 applied: every account unit gets `SELinuxContext=system_u:system_r:unconfined_service_t:s0`.

**What systemd may start in `unconfined_service_t`.** With `NoNewPrivileges=yes` the units start as they are; no `nnp_transition` rule is needed. But systemd may start a unit's program in that domain only if the program's type is one of the domain's entry points: `bin_t`, `shell_exec_t`, `usr_t`, and three container types (`container_ro_file_t`, `container_var_lib_t`, `fusefs_t`), as `sesearch` lists them. Three kinds of program are not, and their units fail with exit 203:

| Program | Type | What the spike does |
|---|---|---|
| Its own programs, in `/usr/local/lib` (as anything in `/usr/lib`) | `lib_t` | labels them `bin_t`, the type of programs in `/usr/libexec` |
| PHP-FPM | `httpd_exec_t` | loads a one-rule module: `(allow unconfined_service_t httpd_exec_t (file (entrypoint)))` |
| podman | `container_runtime_exec_t` | the same rule for `container_runtime_exec_t` |

**Isolation.** With that, AlmaLinux gives the same results as Ubuntu:

| Process | AlmaLinux 9, account units in `unconfined_service_t` |
|---|---|
| Account process, no cage (control) | sees the other home's listing and file, all users and processes, the host's `/tmp`; makes a FIFO: as on Ubuntu, `unconfined_service_t` adds no confinement of its own |
| PHP-FPM pool, app service, cron job | isolated except `/etc/passwd`; `mkfifo` refused; seccomp and no_new_privs set |
| Shell and SFTP (ik-cage) | isolated: one home, 3 users, other processes hidden, a private `/tmp`, `mkfifo` refused |
| Container, podman's default profile; the account overriding Innkeeper's | a FIFO can be made |
| Container with Innkeeper's profile | isolated; `mkfifo` refused |
| Container in ik-cage, through the account's podman service, or under NoNewPrivileges, the `mknod` filter or Landlock | fail, as before |

**Noisy neighbour.** B's page alone: p50 3.13 ms, p95 3.72 ms.

| Noise from A | p50 vs alone | p95 vs alone | A's slice |
|---|---|---|---|
| CPU burn (A limited to one CPU of two) | +18% | +112% | throttled 250 times |
| CPU burn, no limits (control) | +77% | +141% | 2 errors |
| Memory hog | -2% | -1% | `memory.high` 668 times, no OOM kill |
| Fork bomb | -4% | -1% | 195 processes, 2,412 forks refused |
| Disk writer (A at 20 MB/s) | -3% | +4% | 480 MiB written |
| Disk writer, no limits (control) | +4,030% | +3,475% | 2,848 MiB written |

**Project quotas, under SELinux.** ext4 stopped A at 63 MiB and XFS at 64 MiB. On ext4 a subordinate UID's 40 MiB counted against A (A then got 23 MiB). A rootless container stopped at 58 MiB on both. On XFS the subordinate-UID row did not run: the spike's own file was not created (`no such file or directory`), which it was on Ubuntu; this is a gap in the spike, not a quota result.

**PHP-FPM**: the pool's `memory.current` 9 MiB, the master's private memory 2 MiB; a cold start took 50 to 63 ms.

**SELinux** stayed enforcing, with 20 denials: the three refused entry points above, each once before the spike fixed it; podman's switch from `unconfined_service_t` to `container_runtime_t`, refused 12 times for `nosuid_transition` and 4 times under no_new_privs, although the containers with Innkeeper's profile ran; and the spike's own work directory before its relabel.

## Findings so far

Findings 1 to 7 are recorded in ADR-0005 under "Spike preparation", and 8 to 13 under "Server checks".

1. **Rootless containers and FIFOs conflict.** Rootless podman needs setuid `newuidmap` (so no no_new_privs), makes FIFOs itself (so no `mknod` filter), and mounts (so no Landlock file-system rule). FIFOs can be refused inside containers only through the container's own seccomp profile. An account that drives podman itself can override that profile. The exit criterion holds only if accounts get containers through Innkeeper, which sets the profile, and not through podman directly.
2. **A PHP-FPM master per account is affordable only on demand.** An idle master costs about 30 MiB. Masters should start on the first request (the edge holds requests, ADR-0006) and stop when idle. A cold start took 31 to 43 ms.
3. **`SystemCallFilter=` kills by default.** Without `SystemCallErrorNumber=EPERM`, a refused `mknod` ends the process with `SIGSYS` instead of failing the call.
4. **ik-cage needs two more views**, found while testing podman: the account's runtime directory (`/run/user/<uid>`), where tools such as podman keep state and record its path; and the account's own cgroup at `/sys/fs/cgroup`, where Node.js and Java read their memory limit. Both are now in `internal/cage`; other accounts' cgroups stay hidden.
5. **Subordinate IDs overlap the account range.** The distributions' default `SUB_UID_MIN` is 100000, inside Innkeeper's account UIDs (100000–199999). Innkeeper must give out subordinate ranges itself, from far above (the spike uses 1,000,000,000 upwards). With 65,536 IDs each, 32 bits hold about 50,000 ranges above that base, so they should go only to accounts that use containers.
6. **bubblewrap always sets no_new_privs.** setuid programs do nothing in a shell. This is wanted, but it also rules out rootless podman in the cage (finding 1).
7. **Nested user namespaces stay possible in the cage** (`--disable-userns` is not used). Since podman cannot run there anyway, turning them off would shrink the kernel surface. Some tools use them, though, such as headless Chrome's sandbox. This is a decision for the ADR.
8. **On Ubuntu 24.04, the cage fails for accounts, for two reasons.** With `kernel.apparmor_restrict_unprivileged_userns=1`, bubblewrap run by an account cannot write its UID map (`Permission denied`). An AppArmor profile that allows user namespaces (`flags=(unconfined)` with `userns,`) gets past that, attached to `/usr/bin/bwrap`, to a copy of it, or to the cage's launcher. The cage then fails on its own mounts: it shows `/var/lib/mysql/mysql.sock` with `--ro-bind-try`, which skips a missing path but not one the account may not reach, and the runner has MySQL with `/var/lib/mysql` at mode 0700. Every Ubuntu server with MySQL or MariaDB would fail the same way. On AlmaLinux 9, without MySQL, the cage held for a shell and for SFTP.
9. **On AlmaLinux, SELinux decides what account processes may do, and Innkeeper must choose for it.** Processes that systemd starts from binaries without a program label stay in `init_t`, and account apps run from homes need the same care. PHP-FPM runs in `httpd_t`, which may not read sites in homes. Innkeeper must give account units an explicit SELinux context and label web content (or set the matching booleans). This is a decision for the ADR.
10. **`daemon-reload` applies changed limits to running slices**, on systemd 255 and 252. The agent can keep changing limits with a drop-in and a reload.
11. **A PHP-FPM pool cost less than measured in the container**: 8 to 18 MiB for a whole pool with 4 idle workers, under its unit. Starting masters on demand (finding 2) still saves that, but the case for it is weaker; measure again with real sites.
12. **In `unconfined_service_t`, systemd starts only programs that are entry points of that domain** (decision 4): `bin_t`, `shell_exec_t` and `usr_t` are; `lib_t` (anything in `/usr/lib`), PHP-FPM's `httpd_exec_t` and podman's `container_runtime_exec_t` are not. So Innkeeper should install `ik-cage` in `/usr/libexec/innkeeper/`, where it is `bin_t`, rather than `/usr/lib/innkeeper/`, and ship a small policy module in the agent's rpm with the two entry-point rules for PHP-FPM and podman. An app in an account's home (`user_home_t`) cannot be a unit's program either: app units start it through a shell or `ik-cage`. No `nnp_transition` rule is needed.
13. **With decision 4 applied, AlmaLinux matches Ubuntu**: the same isolation, limits that hold (CPU +18% at p50 with A limited, +77% without; disk +4% at p95 with A limited, +3,475% without), and project quotas that count container storage under SELinux.
