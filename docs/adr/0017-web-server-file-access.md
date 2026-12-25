# 0017. How web servers read account files

- **Status**: Proposed (pending the spike run on the test servers)
- **Date**: 2026-12-14

## Context

Three programs will read hosting accounts' files for visitors:

- the edge, which serves static sites itself (ADR-0006);
- Apache, for the Classic PHP profile with `.htaccess` files;
- NGINX, for the NGINX + PHP profile.

Each runs as one system user for every account, so each can read every account's public files. PHP runs as the account's own user in its cage (ADR-0005) and is not concerned here.

An account controls what is in its own document root. Plan §7.3 asks for "race-free symlink protection (as cPanel's EasyApache does)", validated in a P0 spike, with a per-account static file server as the fallback. The [static-file spike](../../spikes/static-files/README.md) tried each attack below against stock Apache 2.4.58, NGINX 1.24 and Go on Ubuntu 24.04:

- **A symbolic link to another account's file**, such as its `.env`, makes the web server read it for the attacker. Apache's `SymLinksIfOwnerMatch` refuses the link, but it checks the path and then opens it. An attacker who swaps a harmless file for a link fast enough wins: 549 leaks in 4,000 requests.
- **A `.htaccess` file that links to another account's file** makes Apache quote that file's first line in the error log. Customers can read their site's error log.
- **A FIFO** (named pipe) in the document root blocks any server that opens it for reading, until the attacker writes to it. Apache blocks on a FIFO in every configuration tried: as a file, as a `.htaccess` file, or swapped in during a request. Each blocked request holds a worker, and enough of them stop Apache for every site on the server.
- **A hard link** to another account's file is refused by the kernel when `fs.protected_hardlinks` is 1, the default on both supported systems.

NGINX's `disable_symlinks if_not_owner` passed every test; so did a Go opener built on `openat2`. A read-only view of `/home` mounted with `nosymfollow` stopped every link attack on Apache and NGINX, but not the FIFOs.

## Decision

1. **Permissions.** When sites arrive (P1):
   - a home directory is `0710`, owned by the account, with the group `innkeeper-web`;
   - a document root is `0750`, with the same group;
   - the web servers' system users are members of `innkeeper-web`.

   The web servers may pass through a home and read the document root; other accounts get nothing. Today homes are `0750` with the account's own group; the account reconciler changes them when sites arrive.
2. **The edge** opens files with `internal/webfs`:
   - It opens the document root once, beneath the account's home, with `openat2`. Links in the home may lead to the document root, but never out of the home.
   - It resolves each name in one `openat2` call, with `RESOLVE_BENEATH`, `RESOLVE_NO_MAGICLINKS` and `RESOLVE_NO_XDEV`. The kernel refuses any link or `..` that leads out of the document root, and any crossing into another mount.
   - It opens with `O_NONBLOCK`, and serves only regular files and directories.

   Links inside the document root keep working.
3. **NGINX** server blocks for accounts' sites get `disable_symlinks if_not_owner;`. NGINX opens each part of the path with `O_NOFOLLOW` and compares the owners of the open files, so this check is race-free. It opens files with `O_NONBLOCK` and refuses anything but regular files. A site's links to its own files keep working.
4. **Apache** sees `/home` through a read-only view that follows no symbolic links:
   - a mount unit makes the view, a bind mount of `/home` with the options `ro` and `nosymfollow`;
   - a drop-in for `apache2.service` or `httpd.service` mounts the view over `/home` in Apache's own mount namespace with `BindReadOnlyPaths=`. Paths are then the same for Apache and PHP-FPM.

   Sites use `Options SymLinksIfOwnerMatch`, so that Apache also refuses special files it sees while checking a path. No link works for Apache, a site's links to its own files included.
5. **Accounts cannot create FIFOs or other special files.** Every process of an account runs under a seccomp filter that refuses `mknod` and `mknodat`:
   - `SystemCallFilter=~mknod mknodat` in the account's units (PHP-FPM pool, applications, cron jobs);
   - the same filter in the `ik-cage` launcher, for shells and SFTP.

   Seccomp filters are inherited, so rootless containers started from these processes get it too. Importers and backup restores skip special files. This is what keeps FIFOs away from Apache; the edge and NGINX are safe without it.
6. **Host requirements.** The node's facts report problems (from now on) when:
   - `fs.protected_hardlinks` is not 1;
   - `/etc/fuse.conf` sets `user_allow_other`. With it, an account's own FUSE mount in its site could answer the web server with links, or never answer.

   The kernel features used are `openat2` (Linux 5.6) and `nosymfollow` (Linux 5.10). Ubuntu 24.04 has 6.8 and AlmaLinux 9 has 5.14.

Before this ADR is accepted, the spike must also run on the test servers:

- **AlmaLinux 9 with SELinux enforcing**: the same results, and any AVC denials.
- **systemd as PID 1**: `BindReadOnlyPaths=` must keep `nosymfollow`. The kernel keeps it when a `nosymfollow` mount is bound again, but systemd remounts the bind read-only itself. If it drops the option, Apache's document roots point at the view's own path instead, and `SCRIPT_FILENAME` is mapped back to `/home` for PHP-FPM.
- **The `mknod` filter** must stop `mkfifo` in each kind of account process, a rootless container included. This belongs to the account isolation spike (ADR-0005).

The server checks ([ADR-0019](0019-server-checks-on-ci-runners.md)) ran the spike on Ubuntu 24.04 and on AlmaLinux 9.9 with SELinux enforcing, with systemd as PID 1 (2026-12-18, [results](../../spikes/static-files/README.md#server-checks-ubuntu-2404-and-almalinux-9-2026-12-18)):

- **`BindReadOnlyPaths=` keeps `nosymfollow`** on systemd 255 and 252, so the drop-in above works as written.
- The table matches the first run on both systems, with no denial logged on AlmaLinux. Apache was started by the script there, not as a service, so it did not run in `httpd_t`.
- **Apache as a service, in `httpd_t`** (PR #12, [results](../../spikes/static-files/README.md#apache-in-httpd_t-on-almalinux-with-adr-0005s-labels-pr-12)): with the site labelled `httpd_user_content_t` and the `httpd_enable_homedirs` boolean (ADR-0005, decision 5), SELinux by itself refused every attack in the table, FIFOs included, even with `FollowSymLinks`. Labels without the boolean break the site. On AlmaLinux this is a second layer; the `nosymfollow` view and the FIFO filter stay, as Ubuntu has no such layer.
- The races found nothing on these 2-CPU machines, so they prove nothing there; the first run's race results stand.
- The `mknod` filter refused `mkfifo` in an app and a cron job on both systems, in the PHP-FPM pool on Ubuntu (on AlmaLinux the pool could not read the site at all), in the cage's shell on AlmaLinux (on Ubuntu the cage did not start; SFTP has no such operation), and in containers with Innkeeper's seccomp profile. A container that the account runs with podman's own profile can still make a FIFO (ADR-0005).

### Apache in the product (P1 slice 3, 2026-12-19)

The agent now writes Apache's configuration for PHP sites (ADR-0021): the read-only `nosymfollow` view of `/home` through `BindReadOnlyPaths=`, `Options SymLinksIfOwnerMatch`, and only a listed set of modules. In a lab in the development container (Ubuntu's Apache 2.4.58 in its own mount namespace with the view, two accounts, and their PHP-FPM masters), the static-file spike's attacks against Apache in that configuration gave:

- a link to the other account's secret: 403;
- a `.htaccess` that is a link to it: 403, with nothing of the secret in the site's error log;
- a link swapped with a harmless file during 2,000 requests: no leak with the view, 271 leaks without it.

The server checks now run these attacks against the installed Apache on both systems (`site.sh attacks`). This ADR can be accepted once they pass there; GitHub Actions refuse jobs at the time of writing.

## Consequences

- There is no patched web server to build and maintain. The protections come from the kernel (`openat2`, `nosymfollow`, seccomp) or from NGINX itself.
- Links behave differently per stack profile, and the docs say so:
  - the edge follows links that stay inside the document root;
  - NGINX follows links to the account's own files;
  - Apache follows none.
- Apache sites cannot use links. A site that needs one, such as Laravel's `public/storage`, can:
  - use the NGINX profile;
  - or ask the panel to turn the link into an Apache `Alias`, which the agent writes after checking that the target belongs to the account (P1).

  Deploys switch releases by changing the document root, not a link. The migration tool lists the links in a site's document root before a move.
- Accounts cannot create named pipes. Tools that need one inside a hosting account fail. This is rare in web hosting, and ordinary pipes between processes still work.
- Isolation depends on host settings that an administrator could change. The node's facts report them.
- The spike script stays in the repository, so a new distribution or web server version can be checked the same way.

## Alternatives considered

- **A patched Apache**, as cPanel ships. We would build and ship our own Apache for two distributions at every security release, and a symlink patch does nothing against FIFOs.
- **Apache's `SymLinksIfOwnerMatch` alone.** It is not race-free (549 leaks in 4,000 requests), and it leaks through `.htaccess` files.
- **A web server per account**, running as the account: the plan's fallback, or Apache's mpm-itk. No account could read another's files through it. But a server process per active account costs memory on dense servers, and mpm-itk reads each request as root before it switches user. It may come later as a premium option.
- **Go's `os.Root` for the edge.** It gives the same guarantee, but it opens every directory on the way for reading, and homes are `0710`: the web server may pass through them, not list them.
- **SELinux categories per account** (MCS), so the web server reads each account's files with a matching label. This is strong, but AlmaLinux only.
