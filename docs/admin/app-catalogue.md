# The app catalogue

Innkeeper can set up some apps for you ([ADR-0027](../adr/0027-app-catalogue-and-wordpress.md)). You choose an app, a name and a domain in the panel, on the project's page, under **App catalogue**. Innkeeper makes the app and its site, with HTTPS and passwords of its own.

| App | What it is | Memory | Disk space |
|---|---|---|---|
| [Ghost](https://ghost.org) | A blog and newsletter, with an editor and members | 600 MiB | 1.9 GiB |
| [Umami](https://umami.is) | Visitor statistics for your sites, without cookies | 250 MiB | 1.4 GiB |
| [Uptime Kuma](https://uptimekuma.org) | Watches your sites and servers, and tells you when one is down | 200 MiB | 650 MiB |
| [WordPress](https://wordpress.org) | Websites, blogs and shops, with thousands of themes and plugins | 150 MiB | 150 MiB |

The figures are for a new app that few people use. The catalogue comes with Innkeeper and changes with its releases.

Seeing the catalogue needs the right to see projects; installing needs the right to manage them.

WordPress is installed into a PHP site: see [WordPress](#wordpress). The others are container apps.

## Installing a container app

1. **Install**, on the app. The panel warns if the project may use less memory than the app needs, or if the server has too little free disk space.
2. **Name**: the app and its site get it. 3 to 32 lowercase letters, digits and hyphens. It cannot be changed later.
3. **Domain**: such as `blog.example.com`. Point it at the server first, as for [any site](edge.md). Leave it empty to try the app at the site's preview address.
4. **Open and set up** opens the app in a new tab. The server downloads it first, which can take a few minutes: the tab waits until the app has started, then goes to the page where you set it up. The panel says what to do there.
5. **Open to everyone**, once you have made your account in the app.

**A new app is closed to visitors until step 5.** They see a page that says *This site is being set up*. For Ghost and Uptime Kuma, the first visitor would otherwise become the owner, and Umami starts with a password that everyone knows. New sites are found quickly, as their certificates are published. The edge's guide says [how a closed site works](edge.md#closing-a-site-to-visitors).

If something is wrong, such as a domain that another site has, nothing is made.

## A container app afterwards

What was made are an ordinary [container app](container-apps.md) and an ordinary site, and everything in those guides applies to them.

- **Passwords and keys** between an app's parts are generated and sealed. You do not need them, and the panel does not show them.
- **The app's address.** An app that must know its address, such as Ghost, gets the site's. When the site gets its first domain, or loses it, Innkeeper changes the app's address too and starts it again. If you set the variable `URL` yourself, it stays as you set it.
- **Updates**: **Update images** brings the app's new versions within its major version, such as Ghost 6. Save your data first, as Innkeeper keeps no copy yet.
- **A newer file.** When a release of Innkeeper changes how an app is installed, the app says so. **See what changes** compares the two files, and **Use the new file** applies it. If you changed the app's file yourself, Innkeeper leaves it to you to make the same change.
- **Remove**, under **Container apps**, removes the app and its site. Tick **Delete its data too** unless you want to keep the data on the server: a new installation gets other passwords and cannot open it, and needs another name.

## WordPress

**Install**, on WordPress, asks for a name and a domain like the other apps, and for:

- the **title** of the website and its **language**;
- the **administrator's user name** and **e-mail**. Do not use *admin*, which attackers try first.

Innkeeper then makes a PHP site, a MariaDB database with its user, and has the server install WordPress. It takes from a few seconds to a minute; longer if the server has no PHP or MariaDB yet. The site shows each step, and is closed to visitors until WordPress is there. It opens by itself then: a new WordPress has an administrator from its first moment, so nobody can take it over.

What you get is what WordPress.org publishes, checked against its checksums, with nothing added to it. In a language other than English, WordPress's own translation comes with it.

- **No password for the administrator.** WordPress makes a random one, which nobody sees. You [sign in from the panel](wordpress.md#signing-in) instead.
- **`wp-config.php`** is written by Innkeeper, with a database password and keys of its own. Only the project can read it. It is yours to change. Innkeeper keeps no copy of the password.
- **The domain.** WordPress keeps the address that it is installed at. If the site gets a domain later, the panel offers to [move WordPress there](wordpress.md#another-address).

**If it fails**, the site shows why, with the last lines of the installation's output. **Try again** starts it from the beginning. **Remove**, on the site, removes what was made for it too: the database and its user.

It installs into a new site only. If the project had a site of that name before, its files are still in `~/sites/<name>/public`: the installation says so and changes nothing. Move them away and try again, or choose another name.

**Afterwards** the site shows its WordPress: its version and updates, a button that signs you in, and a way back from an update. See [WordPress in the panel](wordpress.md). The site, the database and its user are ordinary ones: see [PHP sites](apache-and-php.md) and [databases](databases.md). Removing the site then leaves its files and its database, as for any site.

On the server, an installation is the service `innkeeper-install-<project>-<site>`, which runs as the project's user in its cage, and is gone once it is done. It uses [WP-CLI](https://wp-cli.org), a fixed release that the agent checks by its SHA-256, in `/opt/innkeeper/runtimes`.

## About each container app

- **Ghost** sends its owner a code by e-mail at each new sign-in, unless told not to. The catalogue turns this off, as a server without a mail service could not send it, and nobody could sign in. To send mail, such as newsletters, invitations and forgotten passwords, add Ghost's `mail__` settings to the app's file ([Ghost's documentation](https://docs.ghost.org/config#mail)). You can then set `security__staffDeviceVerification` to `"true"`.
- **Uptime Kuma** is the slim edition. It has no browser of its own, so it cannot watch a page as a browser shows it.
- **Umami** would report its version and system to its makers. The catalogue turns this off.
