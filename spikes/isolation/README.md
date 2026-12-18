# Spike: account isolation

The question, from [ADR-0005](../../docs/adr/0005-account-isolation.md): can stock Ubuntu 24.04 and AlmaLinux 9 isolate hosting accounts from each other without CloudLinux? The exit criteria are:

- limits hold under a noisy neighbour (CPU burn, memory hog, fork bomb, disk writer), while the neighbour's PHP site keeps its response time within 20% of baseline;
- from inside the cage, an account cannot list or read other homes, see other processes, or read `/etc/shadow`;
- project quotas count container storage;
- SELinux stays enforcing with no denials;
- `mkfifo` fails in every kind of account process: PHP, an app, a cron job, a shell, SFTP and a rootless container ([ADR-0017](../../docs/adr/0017-web-server-file-access.md)).

## What is here

- `internal/cage` (in the main tree): ik-cage, the launcher for shells and SFTP. It builds the bubblewrap command line and the seccomp filter that refuses `mknod` and `mknodat`. This is product code; the spike tests it. Its threats are in the [isolation threat note](../../docs/security/threat-note-isolation.md).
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

### Test servers

Not run yet. Ubuntu 24.04 and AlmaLinux 9 reports go here.

## Findings so far

These are recorded in ADR-0005 under "Spike preparation".

1. **Rootless containers and FIFOs conflict.** Rootless podman needs setuid `newuidmap` (so no no_new_privs), makes FIFOs itself (so no `mknod` filter), and mounts (so no Landlock file-system rule). FIFOs can be refused inside containers only through the container's own seccomp profile. An account that drives podman itself can override that profile. The exit criterion holds only if accounts get containers through Innkeeper, which sets the profile, and not through podman directly.
2. **A PHP-FPM master per account is affordable only on demand.** An idle master costs about 30 MiB. Masters should start on the first request (the edge holds requests, ADR-0006) and stop when idle. A cold start took 31 to 43 ms.
3. **`SystemCallFilter=` kills by default.** Without `SystemCallErrorNumber=EPERM`, a refused `mknod` ends the process with `SIGSYS` instead of failing the call.
4. **ik-cage needs two more views**, found while testing podman: the account's runtime directory (`/run/user/<uid>`), where tools such as podman keep state and record its path; and the account's own cgroup at `/sys/fs/cgroup`, where Node.js and Java read their memory limit. Both are now in `internal/cage`; other accounts' cgroups stay hidden.
5. **Subordinate IDs overlap the account range.** The distributions' default `SUB_UID_MIN` is 100000, inside Innkeeper's account UIDs (100000–199999). Innkeeper must give out subordinate ranges itself, from far above (the spike uses 1,000,000,000 upwards). With 65,536 IDs each, 32 bits hold about 50,000 ranges above that base, so they should go only to accounts that use containers.
6. **bubblewrap always sets no_new_privs.** setuid programs do nothing in a shell. This is wanted, but it also rules out rootless podman in the cage (finding 1).
7. **Nested user namespaces stay possible in the cage** (`--disable-userns` is not used). Since podman cannot run there anyway, turning them off would shrink the kernel surface. Some tools use them, though, such as headless Chrome's sandbox. This is a decision for the ADR.
