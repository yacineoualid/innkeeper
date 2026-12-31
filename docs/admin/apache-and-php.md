# Apache and PHP

PHP sites run on Apache with `.htaccess` files, in front of PHP-FPM ([ADR-0021](../adr/0021-php-sites.md)). Innkeeper installs both on a server **the first time one of its sites runs PHP**, and each PHP version the first time a site uses it. A server without PHP sites has neither.

The edge passes a PHP site's requests to Apache, which runs `.htaccess` files and hands `.php` files to the account's own PHP-FPM, in the account's limits and sandbox.

## What the agent installs

The agent installs only from a fixed list in its code. The control plane never names a package.

| | Ubuntu 24.04 | AlmaLinux 9 |
|---|---|---|
| Apache | `apache2` | `httpd` |
| PHP's repository | Ondřej Surý's PPA, `ppa:ondrej/php` | Remi's *safe* repository, with EPEL and CodeReady Builder, which it needs |
| Its signing key | pinned in the agent: `14AA 40EC 0831 7567 56D7 F66C 4F4E A0AA E526 7A6C` | pinned in the agent: `B1AB F71E 14C9 D748 97E1 98A8 B195 27F1 478F 8947` |
| PHP-FPM | `phpX.Y-fpm`, `/usr/sbin/php-fpmX.Y` | `phpXY-php-fpm`, under `/opt/remi/phpXY/` |

Each version comes with the extensions that WordPress and Laravel need: MySQL, PostgreSQL and SQLite drivers, `intl`, `mbstring`, `xml`, `curl`, `gd`, `zip`, `bcmath`, and `opcache` and `sodium` where a version packages them separately.

The repositories accept only packages signed with the pinned key:

- **Ubuntu:** `/etc/apt/sources.list.d/innkeeper-ondrej-php.sources`, signed by `/etc/apt/keyrings/innkeeper-ondrej-php.asc`.
- **AlmaLinux:** `/etc/yum.repos.d/innkeeper-remi-safe.repo`, signed by `/etc/pki/rpm-gpg/RPM-GPG-KEY-innkeeper-remi-el9`.

The distributions' own PHP-FPM services (`phpX.Y-fpm`, `phpXY-php-fpm`) are masked: only Innkeeper's own units run PHP, one master per account and version, in the account's limits and sandbox (ADR-0005).

## How Apache is configured

Apache is the distribution's own service, `apache2` or `httpd`. Innkeeper changes only what it needs:

- **Port:** Apache listens on `127.0.0.1:8008` only. The edge holds ports 80 and 443 and passes PHP sites' requests to Apache. Port 8008 is one that SELinux lets Apache use on AlmaLinux.
  - Ubuntu: `/etc/apache2/ports.conf`.
  - AlmaLinux: the `Listen` line of `/etc/httpd/conf/httpd.conf`.
- **Only the edge may connect.** The rule in `/etc/innkeeper/web-firewall.nft` refuses connections to that port from every user but `innkeeper-edge` and root. The unit `innkeeper-web-firewall.service` loads it at boot, before Apache starts. An account's program therefore cannot go around the edge, or claim to be a visitor.
- **Modules:** Apache loads only those listed. A `.htaccess` file could use some others to run programs as Apache's user, who can read every site (CGI, SSI, Lua), or to show the server's state (`status`, `info`). Those stay off, as does `userdir`.
  - Ubuntu: the agent turns modules on and off with `a2enmod` and `a2dismod`.
  - AlmaLinux: `httpd.conf` includes `/etc/httpd/innkeeper/modules.conf` instead of `conf.modules.d`. A module that a package adds later is not loaded until Innkeeper lists it.
- **`innkeeper.conf`**, in `/etc/apache2/conf-available/` or `/etc/httpd/conf.d/`, sets a few defaults: no version in headers, the edge as the only proxy trusted for the visitor's address, and a default virtual host that answers 403 to any host that is not a site's. The sites' own virtual hosts are in `innkeeper/sites/`.
- **No symbolic links for Apache** (ADR-0017). The mount unit `run-innkeeper-webhome.mount` makes `/run/innkeeper/webhome`, a read-only view of `/home` that follows no symbolic link. A drop-in for Apache's service, `innkeeper.conf` in `apache2.service.d` or `httpd.service.d`, shows Apache that view as `/home`. So a link an account plants never leads Apache out of its site. Apache's user is in the `innkeeper-web` group, which may read sites and nothing else in homes.
- **Room for thousands of sites.** Each of Apache's processes has two log files open for every site. The same drop-in lets it have 65,536 open files, and has systemd start it again whatever ends it.
- **On Ubuntu**, the default site, the `security` configuration (whose settings `innkeeper.conf` replaces) and `serve-cgi-bin` are turned off.

Before any reload, the agent runs `apache2ctl -t` or `apachectl -t`. Then it checks that Apache answers 403 for an unknown host. A change to the drop-in or the view restarts Apache; a change to its configuration reloads it gracefully.

Files that Innkeeper writes start with `Written by innkeeper-agent`: changes made to them by hand are overwritten.

## Each account's PHP

Each account has a PHP-FPM master for each PHP version its sites use, **started by the first request** and stopped when idle:

- **The socket**, `innkeeper-php-<account>-<version>.socket` (such as `innkeeper-php-alice-84.socket`), is always open: `/run/innkeeper/php/alice-84.sock`, owned by root with Apache's group, mode `0660`. Apache can reach it; accounts cannot.
- **The master**, `innkeeper-php-alice-84.service`, runs as the account in its slice (`user-<uid>.slice`), so the account's CPU, memory and process limits hold. systemd hands it the socket, so the first request starts it: the connection waits in the socket's queue for the few tens of milliseconds a start takes.
- **The sandbox** (ADR-0005): the account's own home and nothing else of `/home`, a private `/tmp` (on the server: `/home/.innkeeper/tmp/<project>`, which counts for its [disk space](disk-limits.md)), no other process, the system read-only, and no FIFOs (ADR-0017). On AlmaLinux it runs in `unconfined_service_t`.
- **Idle masters stop**: when no worker had anything to do for 15 minutes, the agent stops the master with its workers. Its socket stays, and the next request starts it again.
- **Workers**: at most one per 64 MiB of the account's memory limit, between 2 and 32. That is how many PHP requests an account works on at once. A project's [plan](plans.md) can say fewer. One worker always waits for the next visitor. When all are busy, another one starts within a second; of those that wait, more than two end again.
- **Sessions** are kept in `~/.php/sessions`, as `/tmp` is emptied whenever an idle master stops.
- The configuration is `/etc/innkeeper/php/alice-84.conf`. The master's own messages go to the journal (`journalctl -u innkeeper-php-alice-84`); PHP's errors go to the site's Apache error log.

The database tools have a master of their own, `innkeeper-php-innkeeper-dbtools`, run as the `innkeeper-dbtools` user with PHP 8.4, on `/run/innkeeper/php/innkeeper-dbtools.sock`, and a virtual host of their own, `innkeeper/sites/innkeeper-dbtools.conf` (see [Databases](databases.md#database-tools)).

## Many visitors at once

Apache serves the PHP sites of all accounts. So that one busy account does not take it from the others, the edge lets only so many requests of an account through to Apache at once: one for each of its PHP workers, and 16 more, which wait in PHP's queue. An account with 1 GiB of memory has 32 such places, for all its sites together.

- **Whoever finds no place waits in the edge**, for up to 10 seconds. That costs the server next to nothing.
- **After that, visitors read "This site is busy"**, with status **503**. Search engines come back later.
- **A place is free once Apache has answered**, not when the visitor hangs up. PHP works on for somebody who has gone, as it only notices when it has something to send.
- **An answer that is on its way does not hold a place**, such as a large download: up to 64 of these go beside the places.

If visitors read that a site is busy, its pages take too long for the number of visitors. The site's logs show which. Faster pages help most: a cache, a query that needs an index, a service elsewhere that does not answer. More memory for the account brings more workers, up to 32.

Apache itself has up to 400 workers for all accounts.

## Each site's virtual host

Each PHP site has a virtual host, `innkeeper/sites/<account>-<site>.conf` under Apache's directory. It names the site's domains and preview (`www.` aliases redirect at the edge), its document root, and its account's socket for its PHP version. It gives PHP:

- **the panel's settings**: memory limit, upload size (also the largest POST), execution time and whether errors show. A setting in the site's own `.user.ini` file wins over the panel's; PHP reads `.user.ini` again within 5 minutes of a change;
- `HTTPS=on`, port 443 and the scheme `https`, as every request reached the edge over HTTPS. Apache's own redirects, such as for a folder without its last slash, keep to HTTPS too.

Three addresses are not the site's own files:

- `/.innkeeper/login` signs people in to the site's WordPress from the panel ([guide](wordpress.md#signing-in)). It does nothing without a ticket;
- `/storage/…` leads to `storage/app/public` beside the document root, if the file is there. Laravel publishes uploads in that folder ([guide](app-catalogue.md#laravel)). A file of the site's own at that address comes first;
- every address answers 503 while the agent puts a copy of WordPress back, or if it could not. The site then has a file in `/etc/innkeeper/closed-sites`.

### Logs

Each PHP site has an access log and an error log, which Apache writes as root in the distribution's own log directory, never in a home. A link an account planted there would otherwise let Apache write to any file.

- Ubuntu: `/var/log/apache2/innkeeper/<account>-<site>/access.log` and `error.log`.
- AlmaLinux: `/var/log/httpd/innkeeper/<account>-<site>/`.

The access log gives each visitor's address, which the edge passes on. PHP's errors go to the error log. The logs rotate daily and are kept 14 days (`/etc/logrotate.d/innkeeper-sites`). A site's logs go when the site goes.

In the panel, **Read its logs** on [the page of a PHP site](first-pages.md#a-sites-page) shows the latest 100 lines of its error log (*Errors*) or its access log (*Requests*), read from the server when asked; **Fetch again** reads them again. Anyone who can see the project's sites can read them (the `hosting.read` permission); reads are not recorded in the audit log. The server must be connected: the control plane asks its agent, which answers within 10 seconds ([ADR-0022](../adr/0022-agent-requests.md)). The agent reads at most the last 256 KiB of a log, opens it without following links, and shows bytes that are not UTF-8 as `�`. Only the current day's file is read, not the rotated ones.

To follow a log as it grows, on the server:

```bash
sudo tail -f /var/log/apache2/innkeeper/alice-blog/error.log
```

### What `.htaccess` files may do

Everything that sites usually use works: rewrites (WordPress, Laravel), redirects, headers, expiry rules, authentication, access rules, `Options`, error documents, MIME types, `SetHandler` and `SetEnv`.

Two directives are ignored: `ProxyFCGISetEnvIf` and `ProxyFCGIBackendType`. With them, one account's `.htaccess` could make Apache send another account's PHP a script and settings of its own, and run code as that account. Innkeeper's own test on Apache 2.4.58 showed this; it is described in [ADR-0021](../adr/0021-php-sites.md). Every virtual host also forces the script PHP runs to be inside its own document root, so a request that a `.htaccess` sends to another account's PHP names a file that PHP cannot see.

Directives that Apache does not know, such as mod_php's `php_value` and `php_flag` lines that sites moved from other hosts often carry, are ignored too, instead of failing the whole site. Put such settings in `.user.ini`. Apache logs every ignored line in its error log (`AH02295` for the two FastCGI directives).

## Look at it

```bash
systemctl status apache2           # or httpd
apache2ctl -M                      # the modules loaded; apachectl -M on AlmaLinux
findmnt /run/innkeeper/webhome     # ro and nosymfollow
sudo nft list table inet innkeeper_web
systemctl list-units 'innkeeper-php-*'   # the accounts' PHP: sockets, and masters that run
```

**"403 Forbidden" on AlmaLinux for files that are there:** SELinux lets Apache read a site's `public` folder and nothing else of a home, by the label that each file has. A new file takes the label of its folder. A file that is *moved* in from another folder, for example with `mv`, keeps its old one. Copy it instead, or have SELinux label the folder again:

```bash
sudo restorecon -R /home/<account>/sites/<site>/public
```

If installing fails, for instance when a repository cannot be reached, the PHP site shows **Failed** (`WebStack`) with the error. The agent tries again by itself.
