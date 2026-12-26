# 0021. PHP sites: Apache, and PHP-FPM per account

- **Status**: Accepted (2026-12-24)
- **Date**: 2026-12-18

## Context

Slice 3 of the [P1 plan](../p1-plan.md) brings PHP sites, the *Classic PHP* profile: Apache with `.htaccess` files, in front of PHP-FPM. Most sites that move from cPanel are PHP, and WordPress, the first catalogue app (slice 8), is one.

What exists, and what is decided:

- **Sites** (ADR-0020) are objects of kind `site` on their project's server. The agent makes each document root, `~/sites/<site>/public`, and gives the edge the routing table of all the server's sites. A route already takes a backend address; slice 2 used only static roots and redirects.
- **The planned decisions** (P1 plan):
  - **D3**: PHP from Ondřej Surý's repository on Ubuntu and Remi's on AlmaLinux, with their signing keys pinned; 8.1 to 8.5, and 7.4 for old sites.
  - **D4**: Apache first; NGINX + PHP follows in slice 8.
- **ADR-0005**, isolation:
  - decision 2: **one PHP-FPM master per account**, started on demand and stopped when idle;
  - decision 4: account units run in **`unconfined_service_t`** on AlmaLinux. systemd starts a program in that domain only if its type is an entry point, so the agent's rpm ships a rule for PHP-FPM's `httpd_exec_t`.
- **ADR-0017**, web servers and account files:
  - **Apache sees `/home` through a read-only view with `nosymfollow`**, mounted in its own namespace with `BindReadOnlyPaths=`;
  - **accounts cannot make FIFOs**: their processes run under a filter that refuses `mknod`;
  - **on AlmaLinux, sites are labelled for the web server**, with the `httpd_enable_homedirs` boolean (ADR-0005, decision 5).

What the spikes measured:

- **An idle PHP-FPM master** holds about 30 MiB. A cold start answered its first request in 31 to 90 ms.
- **Apache as a service in `httpd_t`**, with the labels and the boolean, read only the labelled files. SELinux by itself refused every static-file attack, FIFOs included.
- **PHP-FPM adopts listening sockets it is given.** It reads them from the `FPM_SOCKETS` variable (`path=fd`), which it uses itself to hand its sockets over when it reloads. This was checked in PHP's source for 7.4 and 8.3.

## Decision

1. **A site's kind is *static* or *PHP*.**
   - A PHP site has a **PHP version** and a few **PHP settings** (Q3).
   - A site can change kind both ways. Its document root and domains stay the same.
   - Static files of a PHP site go through Apache too. The edge may serve them directly later, as an optimisation.
2. **Apache, the distribution's, configured by Innkeeper.** It is `apache2` on Ubuntu and `httpd` on AlmaLinux, with the event MPM: one service for the whole server.
   - **Configuration:** the agent writes only files that Innkeeper owns, in the distribution's include directories. It changes two lines that are not its own: the one that sets the listening port, and, on AlmaLinux, the `Include` of `conf.modules.d`, which then loads Innkeeper's list of modules instead.
   - **Network:** Apache listens on `127.0.0.1:8008` only, never on 80 or 443, which the edge holds. 8008 is one of the ports SELinux lets Apache (`httpd_t`) bind on AlmaLinux (`http_port_t`), so no policy change is needed. (This ADR first named 8180, which would have needed one.) While it installs Apache, the agent keeps the service from starting until it is configured.
   - **Only the edge reaches it.** An nftables rule refuses connections to that port from every user but `innkeeper-edge`. An account's process therefore cannot bypass the edge, or forge a visitor's address.
   - **Modules:** only a listed set loads: the ones the sites need (`proxy_fcgi`, `rewrite`, `headers`, `expires`, `remoteip` and the usual authentication modules). Everything else stays off: `status`, `info`, `cgi`, `cgid`, `include`, `lua` and `userdir` among them. With them, a `.htaccess` file could run programs or scripts as Apache's user, which reads every site, or read the server's state. `lua` is in AlmaLinux's default set, so the list replaces that set rather than trimming it.
   - **Each PHP site has a virtual host**, which the agent writes. It names the site's domains and preview, its document root, and `DirectoryIndex index.php index.html`. It sets `Options SymLinksIfOwnerMatch`, and `AllowOverride` as decided in Q4. It hands `.php` files to the account's pool for the site's version.
   - **Apache trusts the edge** for the visitor's address (`X-Forwarded-For`, through `remoteip`) and marks every request as HTTPS, as the edge serves nothing else.
   - **The drop-in for Apache's unit** mounts the `nosymfollow` view over `/home` (ADR-0017). Apache's user joins `innkeeper-web`.
   - **Changes:** the agent checks the configuration (`apachectl -t`) before a graceful reload. A site whose virtual host fails the check is reported *Failed* and left out; the other sites keep working.
3. **PHP-FPM: one master per account and PHP version, started by its socket.** For each account and version its sites use, the agent writes a socket unit and a service.
   - **The socket** is `/run/innkeeper/php/<account>-<version>.sock`. Its owner is root, its group Apache's, its mode `0660`. Apache can reach it; accounts cannot.
   - **The service** runs that version's `php-fpm` as the account:
     - in the account's slice, `user-<uid>.slice`;
     - in ADR-0005's sandbox: `ProtectSystem=strict`, `ProtectHome=tmpfs` with the account's home bound in, `PrivateTmp=yes` *(since ADR-0031 a `/tmp` in a folder of the project's, `/home/.innkeeper/tmp/<project>`, where it counts for its disk space)*, `ProtectProc=invisible` and `NoNewPrivileges=yes`;
     - with the `mknod` filter, set to fail with `EPERM`;
     - in `unconfined_service_t` on AlmaLinux.
   - **PHP-FPM adopts systemd's socket** through `FPM_SOCKETS`, so **the first request starts the master**. The connection waits in the socket's queue during the cold start, so the edge holds nothing.
   - **Pools stay small and stop when idle:**
     - `pm = ondemand`, and workers stop after 10 seconds without work *(since 2026-12-26 `pm = dynamic` with one worker that always waits: with `ondemand`, PHP-FPM can count on a worker that is just about to stop, and then nobody answers the visitor until the next one comes)*;
     - the agent stops a master that has had no worker for 15 minutes *(now: whose workers have done nothing for 15 minutes, which it sees from their processor time and from how often they waited)*; its socket stays, so the next request starts it again;
     - `pm.max_children` follows the account's memory limit.
   - **Only the account's own sites reach its pools.** Apache's user may connect to every pool's socket, and a `.htaccess` file can send a request to any of them (`SetHandler proxy:unix:…`). If it could also choose the script and PHP settings (`ProxyFCGISetEnvIf`), it would run code as the other account. Three measures together stop this. They were tried in a lab (below), after the first idea failed there.
     - **Each virtual host forces the script into its own document root.** A `<Location />` section, which Apache merges after `.htaccess` files, sets `SCRIPT_FILENAME` from the document root and the script's path, removes `PHP_ADMIN_VALUE`, and sends the panel's settings as `PHP_VALUE`.
     - **`.htaccess` files may not set FastCGI parameters**: `ProxyFCGISetEnvIf` and `ProxyFCGIBackendType` are left out of what they may use (Q4, as refined below). Otherwise an `<If>` section in `.htaccess`, which Apache merges after `<Location>`, could undo the first measure.
     - **Each pool sees only its own account's home** (its sandbox). A request that another account's `.htaccess` sends to it names a file inside that other account's site, which the pool cannot open.
     - **Not used:** the first idea was a `<Proxy>` section per pool requiring the request's document root to be in its account's home. It does not apply to proxying that a `.htaccess` file starts, and failed in the lab. Unguessable socket names would not help either: every user can read the sockets' paths in `/proc/net/unix`.
   - **Sessions** go to `~/.php/sessions`, not `/tmp`. A private `/tmp` is emptied whenever the idle master stops, which would sign visitors out.
   - **PHP's errors** go to the site's Apache error log, through FastCGI.
4. **Packages are installed on first use** (Q1), from a fixed list in the agent's code. The control plane never names a package. The list:
   - **Apache**, with the first PHP site on the server;
   - **each PHP version**, with the first site that uses it, together with the extensions that WordPress and Laravel need (`mysqli` and `pdo_mysql`, `pgsql`, `intl`, `mbstring`, `xml`, `curl`, `gd`, `zip`, `bcmath`, `opcache` and `sodium`).

   The repositories (D3) and their keys ship in the agent's package and are turned on when first needed:
   - **Ubuntu:** Ondřej Surý's `ppa:ondrej/php`, with `phpX.Y-fpm` packages;
   - **AlmaLinux:** Remi's repository, with EPEL, which it requires, and its parallel `phpXY-php-fpm` packages under `/opt/remi`.

   The distributions' own PHP-FPM services are masked; only Innkeeper's units run PHP. While a package installs, the site shows *Applying* with what is being installed.
5. **Logs stay out of homes.** Apache writes each site's access and error logs as root, in a folder per site inside the distribution's own log directory: `/var/log/apache2/innkeeper/<account>-<site>/` or `/var/log/httpd/innkeeper/<account>-<site>/`. On AlmaLinux that directory's label already lets Apache write, so no new label is needed. (This ADR first named `/var/log/innkeeper/sites/`, which would have needed one.)
   - Never in a home: a link planted there would make root write to any file.
   - The logs rotate daily and are kept 14 days.
   - The panel is to show a site's latest lines, read by the agent. That needs the control plane to ask an agent for something and wait for its answer, which the agent's stream cannot do yet; the file manager and the terminal of slice 5 need the same. It is the next design step, so slice 3 ships the logs without the panel's view of them.
   - Copies in the account's home come with files and SFTP (slice 5).
6. **SELinux on AlmaLinux.**
   - **Labels:** the agent labels each PHP site's document root `httpd_user_content_t` (`semanage fcontext`, then `restorecon`) and turns on `httpd_enable_homedirs` (ADR-0005, decision 5). Apache only reads; PHP runs as the account in `unconfined_service_t` and writes where the account may, so no `rw` label is needed.
   - **Policy module:** the agent's module gets the rules the server checks show are needed, and no more:
     - Apache (`httpd_t`) connecting to the pools' sockets;
     - an entry point for Remi's PHP-FPM, if its type is not `httpd_exec_t`.
   - Static sites need no label, as the edge runs in `unconfined_service_t`.
7. **The edge** routes a PHP site's domains and preview to Apache's address, keeping the `Host` header and setting `X-Forwarded-For` and `X-Forwarded-Proto`. It still answers the ACME challenges and redirects plain HTTP itself.
8. **Threat note and server checks.** Slice 3 is sensitive (P1 plan), so it comes with a threat note. The server checks, on both systems and with SELinux enforcing on AlmaLinux:
   - make a PHP site in the browser test and fetch a page through the edge, Apache and the account's PHP-FPM;
   - check, from that page, that PHP runs as the account in its sandbox: its own home only, no FIFOs;
   - time a cold start;
   - run the static-file spike's attacks against Apache in its product configuration, `.htaccess` links included;
   - from one account's `.htaccess`, try to reach another account's pool with parameters of its own (decision 3).

   With that, ADR-0017 can be accepted.

## Questions for the owner

The owner took all four recommendations on 2026-12-18.

| | Question | Recommended and decided |
|---|---|---|
| Q1 | **When Apache and PHP are installed.** (a) By the agent, on first use, from the fixed list above. (b) By the installer, which would install Apache and the default PHP on every web server up front, with other versions on first use. | **(a)**. Servers that never run PHP stay without Apache and PHP, and installing takes a minute at most when the first PHP site is made. The agent already runs as root; it installs only from its own list. |
| Q2 | **The default PHP version, and 7.4.** | The default for new sites is the newest version that WordPress supports without exceptions when the slice ships; check it then. **7.4 is offered for old sites only**, marked in the panel as having no security support from the PHP project. Both repositories publish 7.4 for both systems today; the server checks confirm it. |
| Q3 | **PHP settings per site.** (a) A short list in the panel: memory limit, upload size, execution time, and whether errors are shown. (b) A free `php.ini` editor. | **(a)**, applied through the FastCGI parameters that the site's virtual host sends (`PHP_VALUE`). The account's own `.user.ini` files keep working, as cPanel users expect, for anything else. A free editor can come later. |
| Q4 | **What `.htaccess` files may do.** (a) `AllowOverride All`, as on cPanel. (b) A narrower list, such as `AuthConfig FileInfo Indexes Limit` and a few `Options`. | **(a)**, so that sites moved from cPanel work unchanged. What `.htaccess` could abuse is closed elsewhere: links by the `nosymfollow` view, FIFOs by the filter, CGI, SSI and the status pages by leaving their modules off, and other accounts' pools by the check in decision 3. |

**Q4, as refined on 2026-12-19.** `AllowOverride All` lets `.htaccess` files use `ProxyFCGISetEnvIf`, which the lab showed is enough for one account to run code as another (decision 3). Virtual hosts therefore allow every directive class but `FileInfo`, plus each `FileInfo` directive of the loaded modules but `ProxyFCGISetEnvIf` and `ProxyFCGIBackendType` (`AllowOverrideList`). With `Nonfatal=All`, a directive left out, or one that Apache does not know such as mod_php's `php_value`, is ignored and logged rather than failing the site. Sites keep what they use: the lab ran WordPress's rules, cPanel's leftover `AddHandler` line, headers, expiry rules, authentication, `Options`, `SetHandler none` in an uploads folder and `<Files>` rules unchanged. This keeps the owner's aim for Q4, that sites from cPanel work unchanged. The owner confirmed the refinement on 2026-12-19.

## Pool isolation, tried in a lab (2026-12-19)

A lab in the development container ran Ubuntu 24.04's Apache 2.4.58 and PHP-FPM 8.3 with two accounts, alice and bob, each with a pool whose socket Apache's group may use. Bob's `admin/` was password-protected by his `.htaccess`, and alice's `.htaccess` tried to reach his pool:

| Attack from alice's `.htaccess` | No defence | `<Proxy>` rule (first idea) | `<Location>` override | + no `ProxyFCGISetEnvIf` in `.htaccess` |
|---|---|---|---|---|
| `RewriteRule … "unix:…bob.sock…" [P]` | refused by Apache | | | refused by Apache |
| `[P]` to bob's pool by its FastCGI name | fails (no such host) | | | fails |
| `SetHandler` to bob's socket, alice's own file | 404, bob's pool cannot read it | | | 404 |
| `SetHandler` to bob's socket and `ProxyFCGISetEnvIf SCRIPT_FILENAME` bob's admin page | **runs bob's admin page as bob**, past his password | **runs it** | 404 | 404 |
| the same in an `<If>` section | | | **runs it** | 404 |
| the same in an `<If>` within an `<If>` (against an override in `<Location>` within `<If>`) | | | **runs it** | 404 |
| `RewriteRule … [H=proxy:unix:…bob.sock…, E=SCRIPT_FILENAME:…, E=PHP_ADMIN_VALUE:…]` | | | 404 | 404 |
| `SetEnv SCRIPT_FILENAME`, `ProxyFCGIBackendType GENERIC`, `<Else>`, `PHP_ADMIN_VALUE` | | | 404 | 404 |

The last column is what the agent writes. The lab also ran the virtual hosts exactly as the agent renders them, and each account's PHP-FPM master as the account, its socket handed over the way systemd does (`FPM_SOCKETS`, as PHP-FPM logged: "using inherited socket fd=3"). With them, alice's and bob's sites worked, bob's admin page still asked for his password, the panel's settings and HTTPS reached PHP, and all eleven attacks failed. The server checks run a cross-account attack against the installed Apache on both systems (slice 3, fourth pull request).

## Consequences

- **What PHP sites rely on** is the distribution's Apache with Innkeeper's files, plus third-party PHP packages. Both repositories' keys are pinned, and the server checks install from them on every run, so a broken repository shows quickly (P1 plan, risks).
- **Memory:** a PHP site costs nothing while idle. The first request after an idle stop waits for a cold start, about 50 to 90 ms.
- **Apache serves every PHP site.** A broken virtual host is kept out by the check before the reload, so it cannot stop the others.
- **Links:** Apache follows none, as ADR-0017 says. Sites that need one, such as Laravel's `public/storage`, use the NGINX profile (slice 13 since 2026-12-22, ADR-0027) or an `Alias` written by the agent.
- **One more firewall rule** (Apache's port, for the edge only) arrives before slice 10's firewall. It is written with nftables, as slice 10 will be.
- **Slice 3's pull requests:**
  1. **the contract and the panel**: the PHP kind, versions and settings, and changing a site's kind;
  2. **packages and Apache**: the repositories with their pinned keys, installation on first use, Apache's configuration, drop-in and view, and the firewall rule. The server checks install Apache and PHP on both systems; only the edge may listen on 80 and 443;
  3. **pools and virtual hosts**: the socket-started masters, the idle stop, the virtual hosts, the edge's routes to Apache, and the SELinux labels and rules. The server checks run a PHP site from the browser test and time its cold start;
  4. **the logs, the threat note, and the attacks against Apache** in the server checks, including an attack on another account's pool; ADR-0017 is accepted once they pass. Reading the logs in the panel waits for the agent's request channel (decision 5).

## Alternatives considered

- **One shared PHP-FPM master per version.** It saves memory, but its pools run outside the accounts' sandboxes and filter (ADR-0005, decision 2).
- **The edge holds the first request and asks the agent to start the master.** This needs a new path from the edge to the agent. With socket activation, the kernel's queue does the holding.
- **Innkeeper's own Apache instance**, with its own unit and configuration root. The distribution's service would stay untouched, but the configuration, logs and runtime files would need new SELinux labels. The distribution's service keeps its labels, and PR #12 checked it in `httpd_t`.
- **Apache to PHP-FPM over TCP.** Any local process could connect to any pool. A Unix socket is limited to Apache's group.
- **Logs in the account's home.** Apache opens them as root, so a planted link would let an account write to any file.
- **`mod_php` or `mpm-itk`.** With `mod_php`, every account's PHP runs as Apache's user. `mpm-itk` reads each request as root before it switches user. Both lose ADR-0005's isolation.
- **NGINX first.** D4 put Apache first, as WordPress and migrated sites expect `.htaccess`.
