# Threat note: account isolation

This note covers how hosting accounts on one server are kept apart: ik-cage for shells and SFTP (`internal/cage`), the systemd sandbox for an account's services, the `mknod` filter, and the account's slice ([ADR-0005](../adr/0005-account-isolation.md)). Creating accounts and writing their slice drop-ins is in the [accounts threat note](threat-note-accounts.md); web servers reading account files are in the [web files threat note](threat-note-web-files.md).

It is listed for the external security audit. The design is still being tested by the [isolation spike](../../spikes/isolation/README.md); nothing here is in production use yet.

## Assets

- **Other accounts' files**, processes and names on the same server.
- **The server's secrets** in `/etc` (`shadow`, SSH host keys, Innkeeper's own settings).
- **Shared readers**: the web server and root's tools, which a FIFO can block.
- **The server's capacity**, shared by every account.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| An account lists `/home` to learn other accounts' names, or reads a file another account left world-readable | In the cage, the home's parent is a private tmpfs holding only the account's own home. Services see `/home` as a tmpfs with only their home bound (`ProtectHome=tmpfs`, `BindPaths=`) | `TestBuild`; spike rows "Homes", "Other home", "Other's file" |
| An account reads `/etc/shadow`, SSH host keys or Innkeeper's settings | The cage shows only a fixed list of files from `/etc`, read-only, and none of these | `TestBuild`; spike row "/etc/shadow" |
| An account learns other accounts' names and homes from `/etc/passwd` | The cage's `/etc/passwd` and `/etc/group` are written for it, with root, the account and nobody only | `TestPasswdAndGroup`; spike row "passwd" |
| An account sees or signals other users' processes, or reads their command lines | The cage has its own PID namespace and `/proc`; services use `ProtectProc=invisible` | Spike row "Processes" |
| An account reads files in the shared `/tmp`, or plants files there for others | The cage and every service get a private `/tmp` and `/var/tmp` | Spike row "/tmp" |
| An account makes a FIFO that blocks the web server or a root tool | A seccomp filter refuses `mknod` and `mknodat` with `EPERM` in the cage and in services. The cage's filter covers every architecture the kernel can run (x86-64, x32, i386, arm64, arm), refuses the call on an unknown one, and is checked in the kernel. Services use `SystemCallErrorNumber=EPERM`, as the default would kill the process | `TestFilterRefuses`, `TestFilterInKernel`; spike row "mkfifo" |
| An account gains privileges through a setuid program in the cage | bubblewrap sets no_new_privs and drops every capability; the cage's `/usr` is read-only | `TestBuild`; spike column "Seccomp, NNP" |
| Hostile environment variables (`LD_PRELOAD`, a bad `PATH`) reach the cage | The environment is cleared; only `HOME`, `USER`, `LOGNAME`, `SHELL`, `PATH` and the few names the launcher passes on (`TERM`, `LANG`…), if valid, are set | `TestBuild` |
| A crafted account record makes ik-cage bind the wrong directory or run as root | `Build` refuses a bad name, UID or GID 0, a relative or unclean home, a home at the top level, and a relative shell | `TestBuildRefuses` |
| An account escapes its session's terminal with `TIOCSTI` | Non-interactive commands run in a new session (`--new-session`) | `TestBuild` |
| One account starves the others of CPU, memory, processes or disk bandwidth | Everything an account runs is placed in its slice, with the agent's limits | Spike "Noisy neighbour" table |

## Known gaps (accepted for now)

- **Rootless containers.** Rootless podman cannot run under no_new_privs, under the `mknod` filter (its conmon makes a FIFO in the container storage) or under a Landlock file-system rule (which refuses mounts). Inside containers, FIFOs can then be refused only by the container's own seccomp profile, which an account driving podman itself can override. ADR-0005 must decide whether accounts get containers only through Innkeeper. Until then, every shared reader must stay safe with FIFOs: the edge already is ([ADR-0017](../adr/0017-web-server-file-access.md)).
- **The kernel is shared.** The cage is weaker than a virtual machine: a kernel bug reachable from an unprivileged user namespace or a system call can break it. Nested user namespaces are still allowed in the cage.
- **The cage shows the account's own cgroup** at `/sys/fs/cgroup`, read-only, and its runtime directory. Neither holds other accounts' data, but `/sys/fs/cgroup` gives away the account's own usage counters, which it could read anyway.
- **Not yet tested on the target systems.** The spike has run only in a container without systemd, cgroup v2, quotas, SELinux or AppArmor. The test servers decide whether these mitigations hold on Ubuntu 24.04 and AlmaLinux 9.
- **Quotas** (ADR-0005, point 4) and **network rules** (point 5) are not written yet.
