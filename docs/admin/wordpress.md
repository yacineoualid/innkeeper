# WordPress in the panel

A PHP site that has WordPress shows it in the panel, on [the site's page](first-pages.md#a-sites-page): its version, the updates there are, and what you can do with it ([ADR-0027](../adr/0027-app-catalogue-and-wordpress.md)). It does not matter how WordPress came there: from the [app catalogue](app-catalogue.md#wordpress), uploaded, or moved from another server. WordPress must be in the site's own folder, `~/sites/<name>/public`.

The site's server asks WordPress itself each time the page opens, which takes a few seconds. The first time on a server can take a minute or two, while it gets what it asks with. Nothing is added to WordPress for this, and no plugin. Only the [page cache](page-cache.md), if you turn it on, puts a small one there.

Seeing it needs the right to see projects; everything else needs the right to manage them. Each sign-in, update, undoing, copy and move is in the audit log.

## Signing in

**Edit in WordPress**, beside the site wherever it stands, opens WordPress's dashboard in a new tab, signed in. You need no password. You are the administrator there who has your name, or else the first one. If there are several, the site's page has **Sign in** as well, with a choice of them.

The panel asks the server for a ticket, which works once, for a minute, and for that site and administrator only. Your browser gives it to the site at `/.innkeeper/login`. Then WordPress itself signs you in, so plugins that ask for a second factor or keep a log still do.

The dashboard's address must be one of the site's. If it is not, [move WordPress](#another-address) first.

## Updates

The page lists the updates of WordPress, its plugins, its themes and its translations. **Update all** installs them, or choose **Only some of them** first. **Check for updates** asks WordPress.org again; otherwise WordPress asks twice a day.

**They are tried on a copy first** ([ADR-0088](../adr/0088-updates-that-are-tried-first.md)). The site works as always meanwhile, and the page shows how far it is. For a shop with 360 MB of files, it took one to two minutes here. You can close the page.

1. The server makes [a copy](#a-copy-to-try-things-on) of the site, which sends no mail and charges nobody. Nobody meets it, and the plan does not count it as a site. Its files take room while it is there.
2. It looks at **the pages that matter**: the home page, the shop, a product, the basket and the checkout with something in the basket, pages with a form, what the menus lead to, what you worked on last, and the dashboard. Then it updates the copy, and looks at them again.
3. **If nothing is worse, the updates are made on the site**, in the same versions. The server keeps the site as it was before. It looks at the pages again, and if one works no longer, the old state comes back at once.
4. **If something is worse, the server finds out which update it is.** That one stays out, and the others are made. The page says which it was, which page, and what was wrong with it.

Worse is: a page that fails, is empty or leads elsewhere; an error of PHP; a form field, a button or a way to pay that is gone; a missing style or script; or a page that has lost its title or much of its text.

**What it cannot see** is whether a page looks right: the server has no browser. Nor does it try what WooCommerce and others do in the background after an update. Look at the site yourself after a large one.

What stayed out is not chosen any more, and is among [what needs you](first-pages.md). Ask the plugin's maker, or wait for the next version. You can choose it to try it again.

**Update without trying** makes the updates on the site itself, in less than a minute. Take it if you are in a hurry, or have no room for a copy. Only the home page is looked at then, and if that does not work afterwards, the old state comes back.

Some plugins and themes that are paid for are updated by their maker only. The card does not offer their updates if WordPress cannot download them.

### At night, by itself

Under **Updates of WordPress**, turn on **Try updates at night**. Between one and five in the morning, by the server's clock, Innkeeper does all of the above by itself, one site after the other. In the morning, whoever looks after the sites gets one email about all of them: what was updated, and what stayed out and why. If there was nothing to do, there is no email. A version that made something worse is not tried again; the next one is.

On the same page, name up to ten **more pages** that must not break, such as `/offers/`.

WordPress goes on updating itself, as it is set to, such as with small updates that close holes. The server makes no copy then.

## Known holes

When somebody finds a hole in a plugin, its makers close it, and the world is told. From then on, programs look for sites that still have it. Innkeeper knows such holes ([ADR-0089](../adr/0089-known-holes-in-wordpress.md)), and says which a site has.

**A hole that anybody can use** is at the top of the card, in red. It says what somebody can do with it, and which version closes it. **Close it** makes that update alone, tried on a copy first. All other holes are in a list below: these need an account on the site or a click of somebody's, or do little. In a shop, every customer has an account, so a bad hole that needs one counts as one that anybody can use.

**If no update closes it yet**, turn the plugin off until there is one, with the button beside it. Its files and settings stay, and you turn it on again in WordPress. If the site does not work without the plugin, it comes back by itself. *WordPress.org has taken it away* means that no update will come: take another plugin that does the same.

**An email** tells those who look after the site of each hole that anybody can use, once. Others that stay open for more than two weeks are in a weekly one. The holes are among [what needs you](first-pages.md) as well.

### Closed by itself

Under **Updates of WordPress** of a site, turn on **Close holes that anybody can use, within the hour**. Then nobody has to be there. Only the part with the hole is updated, at any time of day, and tried on a copy first. An email says what was closed. If the update made something worse, it says so, and that the hole is still open.

The host can turn this on for all sites, in the console under **Projects › WordPress**.

### What it does not know

- **The list is the public one** ([CVE](https://www.cve.org)). A hole is in it about half a day after it is told. Innkeeper loads it every three hours from its own repository on GitHub, whole and signed. So nobody learns which plugins you have.
- **Paid plugins and themes are known less well.** A site without an entry has no *known* hole, which is no promise.
- **A new plugin is looked at in the next night**, or as soon as somebody opens the page of the site.
- If you have turned off the daily question for new releases of Innkeeper, there is no new list either. The console says when the list is old.

## All WordPress sites in one list

In the console, **Projects › WordPress** shows all WordPress sites, those with the worst holes first. Customers with several have such a list at the end of a site's page **Updates of WordPress**, and resellers under **Projects**.

- **Search for a plugin or a theme** to see who has it, and in which version.
- **Choose sites, or all of them, and press *Update***. On each server, one goes after the other, each tried on a copy first. You can close the page. What made something worse is on the page of the site, and among what needs you.

### Undoing an update

**Undo the last change** puts the copy back, with the files and the database as they were. **What was written to the site since then is lost**, such as posts, comments and orders. The panel asks first. Visitors get a short message while it goes on, usually for a few seconds.

- The copy is kept for 7 days, or until the next update. It is in the project's home, in `~/.innkeeper/wordpress/<site>`, and counts towards its disk space. The project may delete it.
- **Not in the copy**: the folders `uploads` and `cache` in `wp-content`, and those of some backup plugins (`updraft`, `ai1wm-backups`, `wpvividbackups`, `backups-dup-lite`, `backups-dup-pro`). They stay as they are.
- Only the tables that start with the site's own prefix are copied and put back.

This is a way back from an update, and no backup: it is on the same server, and there is only one.

If the copy cannot be put back, the card says why, and visitors cannot see the site until it can. Without its database, WordPress would offer its installation to the first visitor. Choose **Undo the last change** again. If you mend the site by hand, it opens when you load the project's page.

## A copy to try things on

A new theme, a large update, a changed checkout: **try it on a copy first**, where no visitor sees it, and bring it to the site when it is good. Others call this *staging* ([ADR-0087](../adr/0087-a-copy-of-a-wordpress-site.md)).

On the site's page, choose **Make a copy**. A site with 360 MB of files and 100 MB of database took half a minute here. The site goes on meanwhile. The copy is a site of its own beside it, with all files and the whole database, so it takes as much room as the site does, and counts as a site and a database of the plan. If there is no room, nothing is copied and the page says how much is missing. There can be several copies of a site.

**Edit in WordPress** opens the copy's dashboard, and everybody who has an account on the site can sign in there with it. **Look at the copy** opens it for the people of the project. It says in a corner of each page that it is a copy.

### What a copy does not do

- **It sends no mail.** What it would have sent is kept, and *Read the 3 that it kept* shows it, with who would have got it. Sign-in links in there work on the copy. The last 200 are kept.
- **Its jobs rest**: WordPress's own, those of WooCommerce, and the monthly payments of subscriptions.
- **It charges nobody.** Payment plugins that Innkeeper knows are in their test mode, whatever their settings say: Stripe, PayPal, Mollie, WooPayments, Klarna, Amazon Pay, Braintree, Square, Payfast, Paystack, PayPlug and MultiSafepay. They may want test keys of their own before one can pay there.
- **Other payment plugins are not offered there**, as nobody knows how to try them without real money. The page names them. If you have put one into its own test mode in the copy, let it in with a line in the copy's `wp-config.php`, above *That's all, stop editing*: `define( 'INNKEEPER_COPY_PAYMENTS', 'its-id' );`. Separate several with commas.
- **Nobody sees it**, and no search engine has it, until you choose **Open it to everybody**. Search engines are asked to leave it out even then. Remember that the copy has the personal data of the site's customers.
- Nobody gets an email when it does not work.

**What we cannot hold back**: a plugin that speaks with another service by itself does so in the copy, too, when somebody uses it there. Examples are a newsletter, a stock system, or an app on people's phones. Turn such a plugin off in the copy first. And what lies elsewhere, such as pictures in a bucket, is the same for both: do not delete it there.

### Bringing it to the site

Choose **Bring changes to shop** on the copy's page. The server compares the two and lists what was changed in the copy: WordPress itself, plugins, themes, each page, post and product, the pictures, and how the site looks. Choose what goes, and then **Bring them**.

- **What the site has got since stays**: orders, comments, new customers, and the stock. The page says how many there are. Orders and comments that you made in the copy are trials, and stay there.
- **What was changed on both sides is not ticked**, and says so. If you tick it, what was changed on the site is lost.
- **Other things** are not ticked either: other settings, other files, and what plugins keep in tables of their own. Much of this changes by itself when a plugin runs. Choose it if you know what it is, such as the settings of a plugin that you have set up in the copy.
- The address, `wp-config.php`, `.htaccess`, the jobs and the mode of the payment plugins stay those of the site.
- As with an update, the server keeps the site as it was, for 7 days. **If its home page does not work afterwards, that comes back at once.** **Undo the last change** brings it back later, too. Visitors read for some seconds that the site is back in a moment.

The copy stays as it is, and you can go on in it and bring more. Look again at what you have brought: a plugin may show what it kept of an old page until somebody saves that page.

If you have brought a page that is new, the numbers of a shop's next orders jump by a thousand or more, once. Only the numbers do.

### Afterwards

**Remove the copy** takes away all that was made for it: its files, its database and the kept mail. A copy gets old, as the site goes on. Rather make a new one for the next thing.

A network of sites (multisite) cannot be copied. Nor can a site whose pictures or plugins lie outside its own folder by its settings, and the page says so.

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
- A copy has a folder beside its `public`, `~/sites/<copy>/.innkeeper-copy`, with the server's mark, the mail that it kept, and the notes of what it was when it was made. A small plugin in `wp-content/mu-plugins` keeps it quiet. Both are back within a minute if somebody removes them. The plugin does nothing in a site that has no such mark.
- A site that is closed while its copy is put back has a file in `/etc/innkeeper/closed-sites`.
