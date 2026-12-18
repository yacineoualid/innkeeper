# Apache and PHP

PHP sites run on Apache with `.htaccess` files, in front of PHP-FPM ([ADR-0021](../adr/0021-php-sites.md)). Innkeeper installs both on a server **the first time one of its sites runs PHP**, and each PHP version the first time a site uses it. A server without PHP sites has neither.

For now Innkeeper installs and configures Apache and PHP, but does not serve PHP sites yet: their PHP-FPM pools and virtual hosts come with the next step of P1. Until then a PHP site shows **Degraded** (`PhpNotServedYet`), and the edge has no route for it.

## What the agent installs

The agent installs only from a fixed list in its code. The control plane never names a package.

| | Ubuntu 24.04 | AlmaLinux 9 |
|---|---|---|
| Apache | `apache2` | `httpd` |
| PHP's repository | Ondřej Surý's PPA, `ppa:ondrej/php` | Remi's *safe* repository, with EPEL and CodeReady Builder, which it needs |
| Its signing key | pinned in the agent: `14AA 40EC 0831 7567 56D7 F66C 4F4E A0AA E526 7A6C` | pinned in the agent: `B1AB F71E 14C9 D748 97E1 98A8 B195 27F1 478F 8947` |
| PHP-FPM | `phpX.Y-fpm`, `/usr/sbin/php-fpmX.Y` | `phpXY-php-fpm`, under `/opt/remi/phpXY/` |

Each version comes with the extensions that WordPress and Laravel need: MySQL and PostgreSQL drivers, `intl`, `mbstring`, `xml`, `curl`, `gd`, `zip`, `bcmath`, and `opcache` and `sodium` where a version packages them separately.

The repositories accept only packages signed with the pinned key:

- **Ubuntu:** `/etc/apt/sources.list.d/innkeeper-ondrej-php.sources`, signed by `/etc/apt/keyrings/innkeeper-ondrej-php.asc`.
- **AlmaLinux:** `/etc/yum.repos.d/innkeeper-remi-safe.repo`, signed by `/etc/pki/rpm-gpg/RPM-GPG-KEY-innkeeper-remi-el9`.

The distributions' own PHP-FPM services (`phpX.Y-fpm`, `phpXY-php-fpm`) are masked: only Innkeeper's own units will run PHP, one master per account and version, in the account's limits and sandbox (ADR-0005).

## How Apache is configured

Apache is the distribution's own service, `apache2` or `httpd`. Innkeeper changes only what it needs:

- **Port:** Apache listens on `127.0.0.1:8008` only. The edge holds ports 80 and 443 and passes PHP sites' requests to Apache. Port 8008 is one that SELinux lets Apache use on AlmaLinux.
  - Ubuntu: `/etc/apache2/ports.conf`.
  - AlmaLinux: the `Listen` line of `/etc/httpd/conf/httpd.conf`.
- **Only the edge may connect.** The rule in `/etc/innkeeper/web-firewall.nft` refuses connections to that port from every user but `innkeeper-edge` and root. The unit `innkeeper-web-firewall.service` loads it at boot, before Apache starts. An account's program therefore cannot go around the edge, or claim to be a visitor.
- **Modules:** Apache loads only those listed. A `.htaccess` file could use some others to run programs as Apache's user, who can read every site (CGI, SSI, Lua), or to show the server's state (`status`, `info`). Those stay off, as does `userdir`.
  - Ubuntu: the agent turns modules on and off with `a2enmod` and `a2dismod`.
  - AlmaLinux: `httpd.conf` includes `/etc/httpd/innkeeper/modules.conf` instead of `conf.modules.d`. A module that a package adds later is not loaded until Innkeeper lists it.
- **`innkeeper.conf`**, in `/etc/apache2/conf-available/` or `/etc/httpd/conf.d/`, sets a few defaults: no version in headers, the edge as the only proxy trusted for the visitor's address, and a default virtual host that answers 403 to any host that is not a site's. The sites' own virtual hosts will go in `innkeeper/sites/`.
- **No symbolic links for Apache** (ADR-0017). The mount unit `run-innkeeper-webhome.mount` makes `/run/innkeeper/webhome`, a read-only view of `/home` that follows no symbolic link. A drop-in for Apache's service, `innkeeper.conf` in `apache2.service.d` or `httpd.service.d`, shows Apache that view as `/home`. So a link an account plants never leads Apache out of its site. Apache's user is in the `innkeeper-web` group, which may read sites and nothing else in homes.
- **On Ubuntu**, the default site, the `security` configuration (whose settings `innkeeper.conf` replaces) and `serve-cgi-bin` are turned off.

Before any reload, the agent runs `apache2ctl -t` or `apachectl -t`. Then it checks that Apache answers 403 for an unknown host. A change to the drop-in or the view restarts Apache; a change to its configuration reloads it gracefully.

Files that Innkeeper writes start with `Written by innkeeper-agent`: changes made to them by hand are overwritten.

## Look at it

```bash
systemctl status apache2           # or httpd
apache2ctl -M                      # the modules loaded; apachectl -M on AlmaLinux
findmnt /run/innkeeper/webhome     # ro and nosymfollow
sudo nft list table inet innkeeper_web
```

If installing fails, for instance when a repository cannot be reached, the PHP site shows **Failed** (`WebStack`) with the error. The agent tries again by itself.
