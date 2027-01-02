# The app catalogue

Innkeeper can set up some apps for you ([ADR-0027](../adr/0027-app-catalogue-and-wordpress.md)). You choose one on the page [Add a site](adding-a-site.md), to which **Add an app** in the project's **Apps and databases** leads as well, under **One from our list**. Innkeeper makes the app and its site, with HTTPS and passwords of its own.

| App | What it is | Memory | Disk space |
|---|---|---|---|
| [Ghost](https://ghost.org) | A blog and newsletter, with an editor and members | 600 MiB | 1.9 GiB |
| [Laravel](https://laravel.com) | A new app on the PHP framework, for you to build on | 150 MiB | 100 MiB |
| [Umami](https://umami.is) | Visitor statistics for your sites, without cookies | 250 MiB | 1.4 GiB |
| [Uptime Kuma](https://uptimekuma.org) | Watches your sites and servers, and tells you when one is down | 200 MiB | 650 MiB |
| [WordPress](https://wordpress.org) | Websites, blogs and shops, with thousands of themes and plugins | 150 MiB | 150 MiB |

The figures are for a new app that few people use. The catalogue comes with Innkeeper and changes with its releases.

Seeing the catalogue needs the right to see projects; installing needs the right to manage them.

WordPress and Laravel are installed into a PHP site: see [WordPress](#wordpress) and [Laravel](#laravel). The others are container apps.

## Installing a container app

1. **Something else**, and the app. The page warns if the project may use less memory than the app needs, or if the server has too little free disk space.
2. **Where people find it**, as for [any site](adding-a-site.md#where-shall-people-find-it). **Decide later** to try it at an address for now.
3. **Put it online**. The app and its site get their name from the address, or the one that you enter under **More**. It cannot be changed later. The server downloads the app, which can take a few minutes, and the page shows how far it is.
4. **Open it, and make your account** opens the app in a new tab, at the page where you set it up. The panel says what to do there.
5. **Open to everyone**, once you have made your account in the app.

**A new app is closed to visitors until step 5.** They see a page that says *This site is being set up*. For Ghost and Uptime Kuma, the first visitor would otherwise become the owner, and Umami starts with a password that everyone knows. New sites are found quickly, as their certificates are published. The edge's guide says [how a closed site works](edge.md#closing-a-site-to-visitors).

If something is wrong, such as a domain that another site has, nothing is made.

## A container app afterwards

What was made are an ordinary [container app](container-apps.md) and an ordinary site, and everything in those guides applies to them.

- **Passwords and keys** between an app's parts are generated and sealed. You do not need them, and the panel does not show them.
- **The app's address.** An app that must know its address, such as Ghost, gets the site's. When the site gets its first domain, or loses it, Innkeeper changes the app's address too and starts it again. If you set the variable `URL` yourself, it stays as you set it.
- **Updates**: **Get newer images** brings the app's new versions within its major version, such as Ghost 6. [Back the project up](backups.md) first: a new version can change the app's data for good.
- **A newer file.** When a release of Innkeeper changes how an app is installed, the app says so. **See what changes** compares the two files, and **Use the new file** applies it. If you changed the app's file yourself, Innkeeper leaves it to you to make the same change.
- **Remove it**, on the app under **Apps**, removes the app and its site. Tick **Delete its data too** unless you want to keep the data on the server: a new installation gets other passwords and cannot open it, and needs another name.

## WordPress

It is the first choice on the page [Add a site](adding-a-site.md). Under **More** are:

- the **title** of the website and its **language**;
- **your name in it**, with which you are its administrator, and the address that **it writes to**. Do not use *admin*, which attackers try first.

Innkeeper then makes a PHP site, a MariaDB database with its user, and has the server install WordPress. It takes from a few seconds to a minute; longer if the server has no PHP or MariaDB yet. The site shows each step, and is closed to visitors until WordPress is there. It opens by itself then: a new WordPress has an administrator from its first moment, so nobody can take it over.

What you get is what WordPress.org publishes, checked against its checksums, with nothing added to it. In a language other than English, WordPress's own translation comes with it.

- **No password for the administrator.** WordPress makes a random one, which nobody sees. You [sign in from the panel](wordpress.md#signing-in) instead.
- **`wp-config.php`** is written by Innkeeper, with a database password and keys of its own. Only the project can read it. It is yours to change. Innkeeper keeps no copy of the password.
- **The domain.** WordPress keeps the address that it is installed at. If the site gets a domain later, the panel offers to [move WordPress there](wordpress.md#another-address).

**If it fails**, the site shows why, with the last lines of the installation's output. **Try again** starts it from the beginning. **Remove**, on the site, removes what was made for it too: the database and its user.

It installs into a new site only. If the project had a site of that name before, its files are still in `~/sites/<name>/public`: the installation says so and changes nothing. Move them away and try again, or choose another name.

**Afterwards** the site shows its WordPress: its version and updates, a button that signs you in, and a way back from an update. See [WordPress in the panel](wordpress.md). The site, the database and its user are ordinary ones: see [PHP sites](apache-and-php.md) and [databases](databases.md). Removing the site then leaves its files and its database, as for any site.

On the server, an installation is the service `innkeeper-install-<project>-<site>`, which runs as the project's user in its cage, and is gone once it is done. It uses [WP-CLI](https://wp-cli.org), a fixed release that the agent checks by its SHA-256, in `/opt/innkeeper/runtimes`.

## Laravel

**Laravel**, under **Something else** on the page [Add a site](adding-a-site.md), makes a new, empty Laravel app for you to build on. Under **More** you say whether to run a **queue worker** and the **scheduler**.

Innkeeper then makes a PHP site and a MariaDB database with its user, and has the server install Laravel with [Composer](https://getcomposer.org). It takes about half a minute; longer if the server has no PHP or MariaDB yet. As with WordPress, the site is closed to visitors until the app is there. It shows why if it fails, with **Try again**, and only installs into a site that has nothing in it.

**Where it is.** Everything is in `~/sites/<name>`:

- `public` is what the site serves;
- the rest, with your code and `.env`, is beside it, where visitors cannot reach it. The web server cannot read it either.

Change it in the [file manager](ssh-and-files.md), over SFTP or in the terminal. `php` in the terminal needs the site's version first on the path: `export PATH=/opt/innkeeper/runtimes/php-8.4/bin:$PATH`.

**How it is set up.** `.env` is yours to change. Innkeeper writes it once, with a key and a database password of its own, and keeps no copy. The app is set for production: errors are in `storage/logs`, a file for each day, and not on the page. For the details while you build, set `APP_DEBUG="true"` for a moment.

**The domain.** Laravel answers on every domain of the site. When the site gets another one, set `APP_URL` in `.env` to it: Laravel uses it for links in mail and in jobs.

**The queue worker and the scheduler** are ordinary [processes](processes.md) of the project, `<name>-queue` and `<name>-scheduler`:

- the worker runs `php artisan queue:work`. It ends after an hour and starts again, so that it uses new code; **Restart** does so at once;
- the scheduler runs `php artisan schedule:run` every minute.

You can also make them later, with the commands that the form shows and the folder `sites/<name>`. Removing the site does not remove them: remove them under **Apps** first.

**Uploads.** What the app stores on Laravel's `public` disk, in `storage/app/public`, is served at `/storage`. You do not need `php artisan storage:link`; Apache follows no links. Hidden files are not served there, nor is anything with a PHP ending in its name. This works for every PHP site that has a Laravel app beside its `public` folder, also one that you uploaded yourself.

**Newer versions.** The catalogue installs the newest Laravel 13. After that, updating is up to you, with `composer update`. Composer is `/opt/innkeeper/runtimes/composer-*.phar` on the server.

## About each container app

- **Ghost** sends its owner a code by e-mail at each new sign-in, unless told not to. The catalogue turns this off, as a server without a mail service could not send it, and nobody could sign in. To send mail, such as newsletters, invitations and forgotten passwords, add Ghost's `mail__` settings to the app's file ([Ghost's documentation](https://docs.ghost.org/config#mail)). You can then set `security__staffDeviceVerification` to `"true"`.
- **Uptime Kuma** is the slim edition. It has no browser of its own, so it cannot watch a page as a browser shows it.
- **Umami** would report its version and system to its makers. The catalogue turns this off.
