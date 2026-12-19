# Threat note: PHP sites

This note covers PHP sites: Apache with `.htaccess` files, and each account's own PHP-FPM ([ADR-0021](../adr/0021-php-sites.md)), as P1's slice 3 ships them. It builds on the isolation of accounts ([ADR-0005](../adr/0005-account-isolation.md), [threat note](threat-note-isolation.md)) and on how web servers read account files ([ADR-0017](../adr/0017-web-server-file-access.md), [threat note](threat-note-web-files.md)). It is listed for the external security audit.

## Assets

- **Each account's code and data**: its PHP files, the secrets they hold (such as `wp-config.php`), its sessions and uploads.
- **Each account's identity**: code that runs as the account can read and change everything the account owns.
- **The server**: Apache's user reads every site, and Apache starts as root.
- **Availability**: one Apache serves every PHP site on the server.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| One account's `.htaccess` sends a request to another account's PHP-FPM, with a script and settings of its own (`SetHandler proxy:unix:…`, `ProxyFCGISetEnvIf SCRIPT_FILENAME`, `PHP_ADMIN_VALUE`), and runs code as that account | Three measures together (the lab showed that the first alone falls to `<If>` sections in `.htaccess`): each virtual host forces `SCRIPT_FILENAME` into its own document root and drops `PHP_ADMIN_VALUE` from a `<Location>` section, which comes after `.htaccess`; `.htaccess` may not use `ProxyFCGISetEnvIf` or `ProxyFCGIBackendType`, so that its `<If>` sections cannot undo that; and each pool sees only its own account's home, so the script named is one it cannot open. Apache 2.4.58 refuses `RewriteRule … "unix:…" [P]` itself. In a lab, the first idea (a `<Proxy>` rule) and `<If>` sections in the virtual host did not stop it | The lab in ADR-0021 (eleven attacks); `site.sh attacks` in the server checks, through the edge, with a control that the victim's page needs its password; `TestSyncUbuntu` (the virtual host and `AllowOverrideList`) |
| A link in a site leads Apache to another account's files: a plain link, a link swapped in during requests, or a `.htaccess` that is a link (Apache quotes the first line of a bad `.htaccess` in the error log) | Apache sees `/home` through a read-only view mounted `nosymfollow` (ADR-0017), so it follows no link; sites use `SymLinksIfOwnerMatch` too | `site.sh attacks` (a link, a `.htaccess` link, a link-swap race of 2,000 requests). In the lab, the race leaked 271 of 2,000 answers without the view and none with it |
| A FIFO in a site blocks Apache's workers, then every PHP site | Accounts cannot make FIFOs: the `mknod` filter in their PHP-FPM masters, as in their other processes (ADR-0017). On AlmaLinux, SELinux also keeps Apache from FIFOs | `site.sh php` (PHP's `posix_mkfifo` refused) |
| A `.htaccess` file makes Apache run a program as its user, who reads every site (CGI, SSI `exec`, Lua), or shows the server's state (`server-status`, `server-info`) | Apache loads only a listed set of modules; `cgi`, `cgid`, `include`, `lua`, `status`, `info` and `userdir` are not among them. On AlmaLinux the list replaces the default one, which loads `lua` | `site.sh webstack` (`apachectl -M`); `TestEnsureUbuntu`, `TestEnsureRHEL` |
| An account's process connects to Apache directly, going around the edge, or claims a visitor's address in `X-Forwarded-For` | Apache listens on `127.0.0.1:8008` only; an nftables rule lets only `innkeeper-edge` and root connect to it. Apache trusts `X-Forwarded-For` only from loopback, where only the edge can be | `site.sh webstack` (the account refused, the edge and root let in); the lab's run of the rule |
| An account's PHP reads other accounts' files, other processes, or the system's secrets | Each master runs as the account, in its slice, with ADR-0005's sandbox: `ProtectHome=tmpfs` with only its home bound in, `ProtectSystem=strict`, `PrivateTmp`, `ProtectProc=invisible`, `NoNewPrivileges`, no capabilities. On AlmaLinux it runs in `unconfined_service_t` | `site.sh php` (its own home only, `/etc/shadow` refused, the master in the account's slice) |
| An account's PHP takes the server's CPU, memory or processes | The master and its workers run in the account's slice, with its limits; `pm.max_children` follows the account's memory limit | `site.sh php` (the slice); the account limit checks |
| Root writes a log through a link an account planted | Apache writes the sites' logs as root, in the distribution's own log directory, never in a home | `TestSyncUbuntu` (the log directory) |
| The panel's log view reads another file, or hangs on one: the agent, as root, follows a link or opens a FIFO in place of a site's log | The agent builds the path from the site's account and name, which it checks, and a log that its desired state holds; the directory is root's. It opens the log with `O_NOFOLLOW` and `O_NONBLOCK`, reads only a regular file, and at most its last 256 KiB | `TestTailFile` (a link, a FIFO, a cut line), `TestReadSiteLog` |
| Someone reads another project's logs, which hold its visitors' addresses | The control plane checks `hosting.read` on the site's project before it asks the agent; the agent answers only the control plane, over the node's own stream | `TestReadSiteLogChecks`; the browser test reads a log |
| A visitor writes into the log what the panel then runs (a request line or `User-Agent` with markup) | The panel shows the lines as text, never as HTML | `Sites.test.tsx` |
| Reading logs ties up the server or the control plane | Answers are at most 1 MiB, an agent runs 8 requests at a time and refuses more, the control plane keeps 32 waiting per server and gives up after 10 seconds (ADR-0022) | `TestRequestsLimit`, `TestAsk` |
| A bad virtual host stops Apache for every site | The agent checks the configuration before it reloads Apache, and puts back the virtual hosts it changed if the check fails; a reload is graceful | `TestSyncUbuntu` ("a configuration Apache refuses") |
| A tampered package or repository installs other code as root | The agent installs only from its own fixed list, from repositories signed with keys pinned in the agent (Ondřej Surý's and Remi's, fetched by fingerprint); the control plane never names a package | `TestEnsureUbuntu`, `TestEnsureRHEL`; the server checks install from them on every run |
| A PHP site that turns static shows its PHP source, such as `wp-config.php` | The edge never serves PHP source as a file (`.php`, `.phtml`, `.phar` and the like) | `TestServeStatic` |
| Sessions are lost, or read by another account | Sessions live in `~/.php/sessions`, mode 0700, made by the agent without following links; `PHP_ADMIN_VALUE` cannot move them | `TestPHPSiteServedByApache` |

## Known gaps (accepted for now)

- **One Apache serves every PHP site.** A flaw in Apache, or a module it loads, reaches every site's files. Apache's user reads only the sites (the `innkeeper-web` group and, on AlmaLinux, SELinux labels), not the rest of the homes.
- **The panel's PHP settings can be changed by the account**: a `.user.ini` file wins over them. They are the account's own settings, inside its own limits.
- **PHP 7.4 and 8.1 get no security fixes** from the PHP project. The panel offers them for old sites only, marked.
- **The panel shows a log's latest lines, not a live view**, and not the rotated files. Following a log, or reading an older day, is done on the server for now. Reads are not audited, as the owner decided (ADR-0022): they change nothing, and logging every refresh would bury the audit log.
- **AlmaLinux's SELinux rules** for the pools' sockets were written from the policy, not tried: the server checks will show any denial.
- **The defences against `.htaccess` were shown on Apache 2.4.58** (Ubuntu 24.04). AlmaLinux 9's Apache 2.4.62 is checked by the same server checks.
