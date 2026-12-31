# WordPress in the panel

A PHP site that has WordPress shows it in the panel, on [the site's page](first-pages.md#a-sites-page): its version, the updates there are, and what you can do with it ([ADR-0027](../adr/0027-app-catalogue-and-wordpress.md)). It does not matter how WordPress came there: from the [app catalogue](app-catalogue.md#wordpress), uploaded, or moved from another server. WordPress must be in the site's own folder, `~/sites/<name>/public`.

The site's server asks WordPress itself each time the page opens, which takes a few seconds. The first time on a server can take a minute or two, while it gets what it asks with. Nothing is added to WordPress for this, and no plugin. Only the [page cache](page-cache.md), if you turn it on, puts a small one there.

Seeing it needs the right to see projects; everything else needs the right to manage them. Each sign-in, update, undoing and move is in the audit log.

## Signing in

**Edit in WordPress**, beside the site wherever it stands, opens WordPress's dashboard in a new tab, signed in. You need no password. You are the administrator there who has your name, or else the first one. If there are several, the site's page has **Sign in** as well, with a choice of them.

The panel asks the server for a ticket, which works once, for a minute, and for that site and administrator only. Your browser gives it to the site at `/.innkeeper/login`. Then WordPress itself signs you in, so plugins that ask for a second factor or keep a log still do.

The dashboard's address must be one of the site's. If it is not, [move WordPress](#another-address) first.

## Updates

The page lists the updates of WordPress, its plugins, its themes and its translations. **Update all** installs them, or choose **Only some of them** first. **Check for updates** asks WordPress.org again; otherwise WordPress asks twice a day.

1. The server copies the site's files and its database. There must be room for it: if there is not, nothing is changed and the card says so.
2. It updates them, and shows what happens.
3. It asks the site for its home page. **If the page worked before the update and does not work after it, the server puts the copy back at once**, and the card says what was wrong.

Only the home page is checked. Look at the rest of the site yourself, such as the checkout of a shop.

Some plugins and themes that are paid for are updated by their maker only. The card does not offer their updates if WordPress cannot download them.

WordPress goes on updating itself, as it is set to. The server makes no copy then.

### Undoing an update

**Undo the last change** puts the copy back, with the files and the database as they were. **What was written to the site since then is lost**, such as posts, comments and orders. The panel asks first. Visitors get a short message while it goes on, usually for a few seconds.

- The copy is kept for 7 days, or until the next update. It is in the project's home, in `~/.innkeeper/wordpress/<site>`, and counts towards its disk space. The project may delete it.
- **Not in the copy**: the folders `uploads` and `cache` in `wp-content`, and those of some backup plugins (`updraft`, `ai1wm-backups`, `wpvividbackups`, `backups-dup-lite`, `backups-dup-pro`). They stay as they are.
- Only the tables that start with the site's own prefix are copied and put back.

This is a way back from an update, and no backup: it is on the same server, and there is only one.

If the copy cannot be put back, the card says why, and visitors cannot see the site until it can. Without its database, WordPress would offer its installation to the first visitor. Choose **Undo the last change** again. If you mend the site by hand, it opens when you load the project's page.

## Another address

WordPress keeps its own address, and sends visitors there. If that is not an address of the site, for example after you added a domain to a site that had only its preview, or after you uploaded a WordPress from elsewhere, the card says so and offers to **move it**.

This changes the address in WordPress's settings, and in `wp-config.php` if it is there. It also changes the links in its content, in all tables that start with the site's prefix. The server makes a copy first, as for an update, and **Undo the last change** goes back to it. Point the domain at the server before you move WordPress there.

A network of sites (multisite) cannot be moved this way.

## Its emails

WordPress writes to people, such as when somebody forgets a password or fills in a contact form. That works once the project has a domain under **Email**, without a plugin and without a password: see [mail from sites and apps](mail.md#from-sites-and-apps).

## A site whose code does not run

If a plugin or a theme breaks the site, the card shows the error, with what can be read without the plugins. You can undo the last update, or remove the plugin in the [file manager](ssh-and-files.md#the-file-manager), in `wp-content/plugins`. An update then runs without the site's plugins and themes.

## On the server

- What asks and changes WordPress runs as the project's user, in its cage and within its limits, with [WP-CLI](https://wp-cli.org). A site has 45 seconds to answer.
- A change is the service `innkeeper-wordpress-<project>-<site>`: `journalctl -u` shows its output. It goes on if the agent restarts.
- The page at `/.innkeeper/login` is `/usr/share/innkeeper/wordpress/login.php`, which only root can change. It answers on every PHP site, and does nothing without a ticket.
- A site that is closed while its copy is put back has a file in `/etc/innkeeper/closed-sites`.
