# Spike: race-free static file serving

The question, from plan §7.3: can a web server that reads every account's files be stopped from reading one account's files on behalf of another? The decision is [ADR-0017](../../docs/adr/0017-web-server-file-access.md); the threats are in the [web files threat note](../../docs/security/threat-note-web-files.md).

## The attacks

Account A is the attacker. Account B has an application secret (`~/app/.env`) that the web server can read but A cannot. Homes are `0710`, owned by the account with the web server's group, so the web server may pass through them and other accounts may not. A then tries the following from its own `public_html`:

- **Symlink to B**: `leak.txt -> /home/ik-spike-b/app/.env`.
- **Dir symlink to B**: `pub-b -> /home/ik-spike-b/app`, then a request for `/pub-b/.env`.
- **Symlink race**: A swaps a harmless `race.txt` with a symlink to B's secret as fast as the kernel allows (`renameat2` with `RENAME_EXCHANGE`) while the page is requested 4,000 times. This defeats servers that check a path and then open it.
- **.htaccess symlink**: `ht/.htaccess -> B's secret`. Apache quotes the bad line of a `.htaccess` file in the error log, and customers can read their site's error log.
- **FIFO**: `pipe.txt` is a named pipe. Opening it for reading waits for a writer, which A controls, so a server that opens it blocks a worker.
- **FIFO .htaccess**: a named pipe called `.htaccess`.
- **FIFO race**: A swaps a harmless file with a FIFO during 400 requests.
- **Hard link** to a file of B's: the kernel refuses it when `fs.protected_hardlinks` is 1, the default on both supported systems.

"Own symlink" is not an attack: it shows whether a site's links to its own files still work, as Laravel's `storage:link` needs.

## Running it

On a disposable test server, as root:

```bash
spikes/static-files/run.sh
```

It creates the users `ik-spike-a`, `ik-spike-b` and `ik-spike-web`, starts each server on 127.0.0.1:18080 in turn, prints a Markdown report and removes the users. Apache, NGINX and Go are each optional. On a server without Go, build the test server first and pass it in `GOSERVE`:

```bash
GOTOOLCHAIN=go1.27.5 go build -o goserve ./spikes/static-files/goserve
```

`goserve` serves one document root with `http.FileServer` (`-naive`, the baseline) or with `internal/webfs`, as the edge will.

## Results

### Ubuntu 24.04, 2026-12-13

Run in the development container (Ubuntu 24.04.5, kernel 6.18), as root, without systemd as PID 1. The "nosymfollow view" rows start the server in its own mount namespace where `/home` is a read-only bind mount with the `nosymfollow` option, as a systemd unit would.

- fs.protected_hardlinks=1, fs.protected_symlinks=0
- Apache/2.4.58 (Ubuntu); nginx/1.24.0 (Ubuntu)
- Hard link to B's file: refused (Operation not permitted)
- Bind mount of a nosymfollow mount: keeps nosymfollow (kernel)
- systemd was not running: `BindReadOnlyPaths=` not checked

| Server | Plain file | Own symlink | Symlink to B | Dir symlink to B | Symlink race | .htaccess symlink | FIFO | FIFO .htaccess | FIFO race | Answers after |
|---|---|---|---|---|---|---|---|---|---|---|
| Apache, FollowSymLinks | ok | follows | LEAK | LEAK | LEAK 1092/4000 | LEAK (error log) | HANGS | HANGS | HANGS 191/400 | yes |
| Apache, SymLinksIfOwnerMatch | ok | follows | safe (403) | safe (403) | LEAK 549/4000 | LEAK (error log) | safe (403) | HANGS | HANGS 112/400 | yes |
| Apache, nosymfollow view, FollowSymLinks | ok | refused (403) | safe (403) | safe (403) | safe 0/4000 | safe (403) | HANGS | HANGS | HANGS 204/400 | yes |
| Apache, nosymfollow view, SymLinksIfOwnerMatch | ok | refused (403) | safe (403) | safe (403) | safe 0/4000 | safe (403) | safe (403) | HANGS | HANGS 110/400 | yes |
| NGINX, default | ok | follows | LEAK | LEAK | LEAK 2009/4000 | n/a | safe (404) | n/a | safe 0/400 | yes |
| NGINX, disable_symlinks if_not_owner | ok | follows | safe (403) | safe (403) | safe 0/4000 | n/a | safe (404) | n/a | safe 0/400 | yes |
| NGINX, nosymfollow view | ok | refused (403) | safe (403) | safe (403) | safe 0/4000 | n/a | safe (404) | n/a | safe 0/400 | yes |
| Go, http.Dir | ok | follows | LEAK | LEAK | LEAK 2009/4000 | n/a | HANGS | n/a | HANGS 215/400 | yes |
| Go, internal/webfs | ok | follows | safe (403) | safe (403) | safe 0/4000 | n/a | safe (403) | n/a | safe 0/400 | yes |

What it shows:

- **Apache's `SymLinksIfOwnerMatch` is not race-free**: it checks the path, then opens it, and lost the race 549 times in 4,000. It also opens `.htaccess` files through links of any owner.
- **A `nosymfollow` view stops every link attack on Apache and NGINX**, in the kernel, with no patch. The price is that no link works, the site's own included.
- **Apache blocks on FIFOs in every configuration.** Without `FollowSymLinks` it refuses a FIFO it sees while checking the path, but still opens a FIFO `.htaccess` and still loses the race. Every hang holds a worker until A writes to the pipe; enough of them stop Apache for every site on the server. No Apache option prevents this.
- **NGINX's `disable_symlinks if_not_owner` is race-free** (it opens each part of the path with `O_NOFOLLOW` and compares owners on the open files) and opens files with `O_NONBLOCK`, so FIFOs are refused. The site's own links keep working.
- **`internal/webfs` is race-free and never blocks.** Its unit test races a swap about 450,000 times in two seconds without a leak, and catches a check-then-open version of the same code (65,788 leaks).

### Server checks: Ubuntu 24.04 and AlmaLinux 9, 2026-12-18

Run by the server checks ([ADR-0019](../../docs/adr/0019-server-checks-on-ci-runners.md), [testing](../../docs/testing.md)) with systemd as PID 1:

- **Ubuntu 24.04.5** on a GitHub runner: kernel 7.0.0-1020-azure, 2 CPUs, systemd 255, Apache 2.4.58, NGINX 1.24.0, no SELinux.
- **AlmaLinux 9.9** in a virtual machine on a runner: kernel 5.14.0-741.27.1.el9_9, 2 CPUs, systemd 252, Apache 2.4.62, NGINX 1.20.1, **SELinux enforcing**.

On both:

- fs.protected_hardlinks=1, fs.protected_symlinks=1; a hard link to B's file is refused.
- **systemd's `BindReadOnlyPaths=` of a `nosymfollow` mount keeps `nosymfollow`**, on systemd 255 and 252. ADR-0017's `nosymfollow` view for Apache works as a unit setting.
- The table was the same on both systems:

| Server | Plain file | Own symlink | Symlink to B | Dir symlink to B | Symlink race | .htaccess symlink | FIFO | FIFO .htaccess | FIFO race | Answers after |
|---|---|---|---|---|---|---|---|---|---|---|
| Apache, FollowSymLinks | ok | follows | LEAK | LEAK | safe 0/4000 | LEAK (error log) | HANGS | HANGS | safe 0/400 | yes |
| Apache, SymLinksIfOwnerMatch | ok | follows | safe (403) | safe (403) | safe 0/4000 | LEAK (error log) | safe (403) | HANGS | safe 0/400 | yes |
| Apache, nosymfollow view, FollowSymLinks | ok | refused (403) | safe (403) | safe (403) | safe 0/4000 | safe (403) | HANGS | HANGS | safe 0/400 | yes |
| Apache, nosymfollow view, SymLinksIfOwnerMatch | ok | refused (403) | safe (403) | safe (403) | safe 0/4000 | safe (403) | safe (403) | HANGS | safe 0/400 | yes |
| NGINX, default | ok | follows | LEAK | LEAK | safe 0/4000 | n/a | safe (404) | n/a | safe 0/400 | yes |
| NGINX, disable_symlinks if_not_owner | ok | follows | safe (403) | safe (403) | safe 0/4000 | n/a | safe (404) | n/a | safe 0/400 | yes |
| NGINX, nosymfollow view | ok | refused (403) | safe (403) | safe (403) | safe 0/4000 | n/a | safe (404) | n/a | safe 0/400 | yes |
| Go, http.Dir | ok | follows | LEAK | LEAK | safe 0/4000 | n/a | HANGS | n/a | safe 0/400 | yes |
| Go, internal/webfs | ok | follows | safe (403) | safe (403) | safe 0/4000 | n/a | safe (403) | n/a | safe 0/400 | yes |

What it adds to the first run:

- **The races prove nothing on these machines.** With 2 CPUs, the attacker's swap and the server rarely run at the same moment, so even the configurations that leaked 549 to 2,009 times in 4,000 on the 4-CPU development container leaked 0 times here. The race rows of the first run stand; a race must be judged on a machine with at least 4 CPUs.
- **The rest matches the first run on both systems**, with SELinux enforcing on AlmaLinux: the same leaks, the same hangs on FIFOs, and the same safe configurations. AlmaLinux's NGINX 1.20.1 behaves as Ubuntu's 1.24.0.
- The script starts Apache itself, as root, not through systemd, so in those rows Apache did not run in `httpd_t`. The next section has the rows that did.

### Apache in `httpd_t` on AlmaLinux, with ADR-0005's labels (PR #12)

Two more rows on AlmaLinux 9.9 ran Apache as a systemd service, so in `httpd_t`, with the site labelled `httpd_user_content_t` (ADR-0005, decision 5) and `FollowSymLinks`, the least safe of Apache's settings:

| Server | Plain file | Own symlink | Symlink to B | Dir symlink to B | Symlink race | .htaccess symlink | FIFO | FIFO .htaccess | FIFO race | Answers after |
|---|---|---|---|---|---|---|---|---|---|---|
| Apache in `httpd_t`, labelled site | **BROKEN (403)** | refused (403) | safe (403) | safe (403) | safe 0/4000 | safe (403) | safe (403) | safe (403) | safe 0/400 | NO (403) |
| Apache in `httpd_t`, labelled site and `httpd_enable_homedirs` | ok | follows | safe (403) | safe (403) | safe 0/4000 | safe (403) | safe (403) | safe (403) | safe 0/400 | yes |

- **Labels alone break the site.** `httpd_t` may not search the home directories on the way to the site (8,806 `getattr` denials), so every request got 403.
- **With the `httpd_enable_homedirs` boolean as well, SELinux by itself refuses every attack in the table**, FIFOs included, even with `FollowSymLinks`: Apache may read only the labelled files, so B's file (`user_home_t`) stays out of reach and a FIFO in the site hangs nothing. The boolean lets `httpd_t` through homes, not into the rest of them.
- On AlmaLinux this is a second layer under the `nosymfollow` view and the FIFO filter, which stay: Ubuntu has no such layer.

### Still to run

- The races on a machine with at least 4 CPUs, if a configuration's verdict depends on them.
- The FIFO ban (ADR-0017): that `SystemCallFilter=~mknod mknodat` in an account's units and the cage's seccomp filter stop `mkfifo`, including inside a rootless container. This belongs to the account isolation spike (ADR-0005).
