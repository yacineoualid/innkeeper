# Threat note: web servers and account files

This note covers how web servers read hosting accounts' files: the edge's static file server (`internal/webfs`), and Apache and NGINX as origin servers ([ADR-0017](../adr/0017-web-server-file-access.md)). PHP runs as the account itself and is covered by the account isolation work ([ADR-0005](../adr/0005-account-isolation.md)).

It is listed for the external security audit.

## Assets

- **Files the web server can read but the account cannot**: other accounts' application secrets (`.env`, `wp-config.php`), their sites' files, and anything else readable by the web servers' group.
- **The web servers' workers**, shared by every site on the server.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| An account links a file in its site to another account's file, and the web server reads it for the attacker | The edge resolves names with `openat2` and `RESOLVE_BENEATH`, so no link or `..` leads out of the document root. NGINX uses `disable_symlinks if_not_owner`. Apache sees `/home` through a `nosymfollow` view and follows no link | `TestOpen`; spike rows "Symlink to B" and "Dir symlink to B" |
| An account swaps a harmless file for such a link while the server is checking it | All three checks happen in the kernel as the file is opened, or on the open file (NGINX), so there is no gap between check and use | `TestSwapRace` (about 450,000 swaps in two seconds; it catches a check-then-open version); spike row "Symlink race" |
| An account replaces its document root, or the home path, with a link | The edge opens the home with `RESOLVE_NO_SYMLINKS` and the document root beneath it, once; links may stay inside the home only | `TestOpenDocroot` |
| A link through `/proc` (`/proc/self/root/…`) or into a file system the account mounted | `RESOLVE_NO_MAGICLINKS` and `RESOLVE_NO_XDEV`. The node's facts report `user_allow_other` in `/etc/fuse.conf`, without which the web server cannot enter an account's FUSE mount | `TestOpen` (`magic.txt`), `TestCheckHost` |
| An account hard-links another account's file into its site | The kernel refuses it while `fs.protected_hardlinks` is 1; the node's facts report a server where it is not | `TestCheckHost`, `TestCollectFactsHardlinks`; spike line "Hard link" |
| A `.htaccess` link makes Apache quote another account's file in the error log | Apache follows no link in the `nosymfollow` view | Spike row ".htaccess symlink" |
| A FIFO in a site blocks the edge's workers | The edge opens with `O_NONBLOCK` and serves only regular files and directories | `TestOpen` (`pipe.txt`), `TestOpenKinds` |
| A FIFO blocks Apache's workers, as a file, a `.htaccess` file or swapped in during a request, until every site on the server stops | Accounts cannot create FIFOs: a seccomp filter refuses `mknod` and `mknodat` in every account process, and importers and restores skip special files. NGINX opens with `O_NONBLOCK` and refuses non-regular files | Spike rows "FIFO", "FIFO .htaccess", "FIFO race". The filter is tested in the account isolation spike |
| The web server reads a directory it should only pass through | Homes are `0710` and document roots `0750`, with the web servers' group; `openat2` needs only search permission on the way | `TestSearchPermissionOnly` (run unprivileged in CI) |

## Known gaps (accepted for now)

- The edge's static server, the Apache and NGINX configurations and the FIFO filter arrive with sites in P1. Until then only `internal/webfs` and the host checks exist.
- The spike has run on Ubuntu 24.04 in a container without systemd. AlmaLinux with SELinux, systemd's `BindReadOnlyPaths=` and the `mknod` filter are checked on the test servers before ADR-0017 is accepted.
- Rootless containers cannot run under the `mknod` filter: podman itself makes a FIFO in the container storage, in the home, and an account driving podman directly can let its containers make FIFOs ([isolation spike](../../spikes/isolation/README.md)). Shared readers must therefore stay safe with FIFOs even after the filter arrives, and must not read container storage.
- If an account already has a FIFO when the filter arrives (from an old import, for example), Apache can still block on it. The agent should look for special files in homes when the filter is turned on.
- Anything inside an account's own home that the web server can read but the account cannot would be exposed through the edge's links within the document root. Innkeeper must keep no such file in a home.
