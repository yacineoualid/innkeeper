# 0087. A copy of a WordPress site, and the way back to the live one

- **Status**: Accepted (2027-01-02), with the three questions decided as recommended
- **Date**: 2027-01-02

## Context

Whoever changes a WordPress site with Innkeeper changes the one that visitors see. An update makes a copy first, and that comes back if the home page breaks ([ADR-0027](0027-app-catalogue-and-wordpress.md)). But nobody can look at a new theme before the visitors do, or find out that the update breaks the checkout and not the home page.

The [plan of P6](../p6-plan.md#1-a-copy-of-a-wordpress-site-m) asks for a copy beside the site, which disturbs nobody, and for a way back. Others sell this as *staging*. What goes wrong with it is well known, and most of it comes from two things:

- **The copy acts.** It sends the customers of a shop the mails that they had already, charges the monthly payments a second time, and writes into the live site's cache, as both use the same one.
- **What makes it a copy comes along on the way back.** The live site then asks search engines to stay away, or takes payments in test mode, and nobody notices for a week.

And the way back is where things get lost. A shop goes on selling while somebody works on its copy. Whoever then puts the copy's database in the place of the live one deletes the orders of three days.

Tried on 2027-01-02 with a shop with WordPress 7.2, WooCommerce 11.4 and four payment plugins: 364 MiB of files, and 94 MiB of database with 20,000 posts and 30,000 orders. The copy took 30 seconds, and to say what was changed in it took 3.

## Decision

### The copy

1. **A copy is a site** of the same project, with its own database and user, its own address before any domain, and the PHP version and settings of the live one. It is closed to visitors from the start, and stays so until its owner opens it. Nobody gets an email when it does not work. It counts as a site and a database of the plan, and its files as the project's space. There can be several of a site, and none of a copy.
2. **The server makes it as it installs an app** ([ADR-0027](0027-app-catalogue-and-wordpress.md), decision 5): as the project, in its cage, in a folder beside the place where it goes. So nobody ever meets half a copy, a restart of the server only makes it begin again, and one that fails can be tried again. What was copied goes at once if it fails, as the live site may need the room.
3. **The live site is only read.** Its database comes as it was at one moment. The copy's own database user cannot reach the live site's database, and the script looks which database the copy gets before it changes anything in it.
4. **What may lead back to the live site is not copied, or is changed:**
   - Files for a cache or a database connection of their own (`object-cache.php`, `advanced-cache.php`, `db.php`), caches, and the backups of other tools stay behind.
   - What a link leads to outside the site's folder is copied in its place. A site whose pictures or plugins are in such a folder by its settings cannot be copied, and is told so.
   - The address and the folder are changed in the files with settings and in the database, also in what plugins keep serialized. We do that with a program of our own. WP-CLI's took 81 seconds for it here, or 4 if it may mistake `example.com.au` for `example.com`. Ours takes 5, and mistakes neither. The move of a site to another address uses it, too.
   - Rules in `.htaccess` for the live site's address are left out. They would lead everybody away from the copy.

### What keeps it quiet

5. **Nothing that makes it a copy is in its database.** A small plugin of ours, which WordPress always loads, holds it back from outside each time that a page is made. So nothing of that can come to the live site with the tables. If the plugin itself got there, it would do nothing: it only works where the server's own mark stands beside the site's folder.
6. **Mail is kept, and not sent.** The plugin takes the place of WordPress's function for it, before any plugin for mail can. The panel shows what would have gone out, and to whom. Programs in the copy that send without WordPress are held by the server's `sendmail`, which sees from where it was called.
7. **Jobs rest**: WordPress's own, those of WooCommerce and its many relatives, webhooks, and the monthly payments of subscriptions.
8. **Nobody is charged.** Payment plugins that we know are in their test mode, whatever their settings say: Stripe, PayPal, Mollie, WooPayments, Klarna, Amazon Pay, Braintree, Square, Payfast, Paystack, PayPlug and MultiSafepay. For each we have read in its code what decides it. **Those that we do not know are not offered in the copy**, and the panel names them (question 1).
9. **No search engine has it.** It is closed, and it says on each page that it wants to be left out.
10. **It says that it is a copy**, in a corner of each page, in the administration and where one signs in, in English or German. WordPress itself knows, too (`WP_ENVIRONMENT_TYPE` is `staging`), which many plugins heed.

What we cannot hold back: a plugin that speaks with another service by itself, such as one for newsletters or for the stock, does so in the copy when somebody uses it there. What lies elsewhere, such as pictures in a bucket, is the same for both. The guide says so.

### The way back

11. **What was changed in the copy goes to the live site, and nothing else.** The plan had whole tables in mind, with a warning about what would be lost. Tried with a shop, that is worse than it sounds: orders take their numbers from the table of the pages. After an exchange of that table, the next order gets a number that is taken, and the checkout fails. So it goes by files and by rows.
    - When the copy is made, the server notes what each file and each row was, in the copy's own folder. So it can tell what somebody changed in the copy, and what has changed on the live site since.
    - What is made in the copy gets **numbers of its own**, from a thousand above the last one. The live site goes on below that. So a new page of the copy and a new order of the live site never have the same number. If a shop should get that far in the meantime, the server sees it, and nothing is brought.
12. **It is named as people know it**: WordPress itself, a plugin, a theme, each page, post and product, the pictures, and *how the site looks*, which is the theme's settings, menus, templates and the site's name. Besides, there are other settings, other files, and what plugins keep in tables of their own. A plugin or theme goes as a whole. If it was turned on in the copy, it is turned on.
13. **What the live site has got stays.** Orders, comments and people of the copy are trials, and never go along. Those of the live site are not touched, nor the stock of what it sells. The panel says what there is: *3 orders and 12 comments since*. The address, `wp-config.php`, `.htaccess`, the switch for search engines, the jobs and the mode of each payment plugin stay those of the live site.
14. **What was changed on both sides is said**, and only goes along if somebody ticks it. If the live site changes something between the look and the deed, nothing happens at all, and the panel asks for another look.
15. **The live site is kept before**, as with an update, for seven days and with the same way back. If its home page works no longer afterwards, or if anything fails on the way, the old state comes back by itself. WordPress tells visitors for some seconds that it is back in a moment.
16. **Removing a copy removes all that was made for it**: the site, its files, its database and its user. The dialog says so. Other sites leave their files and database behind, as people have put things there; a copy can be made again.

## Questions for the owner (decided as recommended, 2027-01-02)

1. **Payment plugins that we do not know.** (a) They are not offered in the copy, and the panel names them. Whoever has put one in its own test mode can let it in with a line in the copy's `wp-config.php`. (b) They stay as they are, and the panel warns, as the plan says. — **(a)**. A warning is read by the one who made the copy, and not by the colleague who tries the checkout. And a refund of a copied order would be a real one.
2. **Row by row, and not by tables** (decision 11). (a) As here. (b) Chosen tables or all, with a warning, as the plan says. — **(a)**. With (b), the warning would say that the last three days of a shop are lost, and would be right.
3. **What is chosen from the start on the way back?** (a) What somebody works on: WordPress, plugins, themes, pages, pictures and the look. Not chosen are other settings, other files and plugins' tables, where much changes by itself, and what was changed on both sides. (b) Nothing. (c) All. — **(a)**. It is what one expects of *bring it to the live site*, and the list is there to read.

## Consequences

- The site's page, the API and the desired state of a server know of copies. The agent keeps the plugin and the mark in place, as it does with the plugin of the page cache.
- Slice 2 of P6, updates that are tried first, makes such a copy by itself and takes it away afterwards.
- A payment plugin can change what decides its test mode. We asked Stripe, PayPal, Mollie and WooPayments in a copy which mode they are in, and have to do so again now and then.
- The notes on a copy take room, too: 11 MB for the shop above. They belong to the copy, and go with it.
- **Order numbers of a shop jump once** by a thousand or more when a page that is new in the copy comes to the live site, as the shop counts on from there. The guide says so.
- Plugins do not hear of a page that came by rows. What the big ones keep of it, we have them make anew: WooCommerce its prices, Yoast SEO its notes, Elementor its styles. Others do so when somebody saves the page.
- A copy is as large as the site. A plan that is more than half full has no room for one, and says so before.

## Alternatives considered

- **Changing the copy's settings in its database**, as most tools do: the switch for search engines, the test mode, the list of active plugins. It is simpler, and it is how the live site gets them on the way back.
- **A copy that shares the live site's files** and has only its own database. It would take no room, and the first deleted picture would be gone from both.
- **Replacing tables, or all of the live site, with the copy's.** It is the fastest, and loses what happened in between. See decision 11.
- **Writing down each change in the copy while it happens**, to do the same again on the live site. Two firms sell this. It needs a program between WordPress and its database, and fails as soon as the live site is not what it was.
- **Saving each page on the live site by WordPress's own way**, so that all plugins hear of it. Some of them then tell the world of it: a newsletter goes out, a post appears elsewhere.
- **Holding back all requests to the outside** from the copy. Nobody could install a plugin there, which is what it is for. And what gets through is what we would have to list.
- **Keeping the live site's `.htaccess`.** Nearly each site has a rule in it that leads to its own address.
