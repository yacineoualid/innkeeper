# 0005. Account isolation with cgroups v2 and a namespace cage

- **Status**: Proposed (pending the P0 isolation spike)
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

## Consequences

- No extra licence; relies on mature kernel and systemd features.
- Depends on cgroup v2 (the default on both MVP operating systems).
- The cage is weaker than a full VM; the threat model and external audit must cover escapes.

## Alternatives considered

- **CloudLinux**: proven, but a paid licence per server, which is what Innkeeper removes.
- **One container or microVM per account** for everything: strong isolation but much higher memory use per account on dense shared hosting; may be offered later as a premium tier.
