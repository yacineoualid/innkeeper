# Threat note: copies of WordPress sites

**Date**: 2027-01-02. **Covers**: making a copy of a WordPress site, what holds the copy back, the mail that it would have sent, bringing changes to the live site, and removing the copy ([ADR-0087](../adr/0087-a-copy-of-a-wordpress-site.md); `internal/agent/wordpress-copy.sh`, `wordpress-compare.sh`, `wordpress-change.sh` and `wordpresscopies.go`, `internal/agent/webstack/copy.php`, `copy-changes.php`, `address.php` and `copy-settings.php`, `internal/hosting/wordpresscopies.go`, `internal/sendmail/hold.go`). What the panel does with a WordPress besides is in the note on [the app catalogue](threat-note-app-catalogue.md#wordpress-in-the-panel), and what a project can do on a server in the one on [isolation](threat-note-isolation.md). It is listed for the external security audit.

## Assets

- **The live site**: its files, its database, and the room that it needs to go on.
- **The people whom it knows.** A copy of a shop has all its customers, their orders and, at some payment firms, a way to charge them.
- **What the copy would have sent**, such as links with which one sets a new password.
- **The files of other projects**, and those of the server.

Who attacks: nobody, mostly. A copy does harm by itself, as it believes that it is the live site. Besides, a customer who wants out of their project, and a live site that somebody has broken into.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| The copy writes into the live site's database | It gets a database and a user of its own, and that user can use no other. What is copied goes there by the new name and password, and not by what `wp-config.php` says. Before the script changes anything by WordPress's own way, it asks which database it is in, and stops if that is another one | The lab; `TestCopyWordPress` (the names) |
| It writes into the live site's cache, so that visitors see the copy's pages | The files that connect WordPress to a cache or another database stay behind (`object-cache.php`, `advanced-cache.php`, `db.php`), and the names in a cache get a word of the copy's own before them | The lab |
| It changes or deletes the live site's pictures, as a link or a setting leads there | What a link leads to outside the site is copied in its place. A site whose folders for plugins or pictures are elsewhere by its settings cannot be copied | The lab (a link in the pictures) |
| It sends mail to the live site's customers | The plugin that the server puts there has WordPress's function for mail before any other plugin, and keeps what would go out. The server's own `sendmail` holds the mail of every program that runs in the copy's folder, or was started by it. The agent looks each minute whether the plugin and the mark are there. The copy is not finished without them | `TestCopyHook`, `TestCopyOf`, `TestHold`, `TestCopySite`; the lab; the server checks (`wordpress-copy.sh`: three ways to send) |
| It charges them: monthly payments that are due, or somebody who tries the checkout | Jobs rest, WooCommerce's too. Payment plugins that we know are in their test mode, whatever their settings say. All others are not offered, so they neither take money nor give it back | `TestCopyHook`; the lab, with the real Stripe, PayPal and Razorpay plugins |
| A search engine finds the copy beside the site | It is closed to visitors from the start, and says on each page that it does not want to be found, also if its owner opens it | `TestCopyHook`, `TestCopyWordPress` |
| What holds the copy back gets to the live site, and holds that back | It is outside the database, and works only where the server's mark stands beside the site. The agent removes the plugin from a site that is no copy | `TestCopyHook` (a site that is no copy), `TestCopySite` |
| A stranger reads the mail that was kept, with a link for a new password in it | It lies outside the folder that visitors see, for the project's user alone. Who may manage the project can read it in the panel, as they could in the files | `TestCopyHook`, `TestReadHeldMail`, `TestWordPressServiceAccessRules` |
| A mail that was kept does harm in the panel | The site's own code wrote it. It is cut to length, loses control and direction characters, and is shown as text | `TestReadHeldMail` |
| The project leads the agent, as root, to files that are not its own: with a link in the place of the mark, of the mail or of the copy's folder | The agent opens one folder after the other without following links, or through a handle on the home that nothing leaves (`os.Root`) | `TestCopySite`, `TestReadHeldMail` |
| Copying runs the code of a site that somebody has broken into | As everything that reads a WordPress, it runs as the project, in its cage, its slice and its limits. The copy has what the live site has, and so the intruder's files, too: it is as sick as the site, and as closed in | `TestCopyInstallation` (the service) |
| A copy fills the plan, and the live site cannot write any more | The script measures first, and says how much is missing. If it fails on the way, what it copied goes at once. The plan's limits hold as for any site | The lab (no room, and a wrong password) |
| Half of the copy is from before an update, and half from after | While a WordPress is being changed, no copy of it begins, and while it is being copied, no change does | `TestCopyInstallation` |
| A copy is made of another project's site | The control plane takes the site's own project, and the agent looks for the site by its name in that project only | `TestCopyInstallation`, `TestCopyWordPress` |
| Changing the address breaks what plugins keep, or runs code that lies in it | The program changes the texts and the lengths before them, and never makes an object of anything | `TestChangeAddress` |
| Removing a copy removes something else | Only the folder that was made for it, if it is still in the usual place, and only the database and the user that were made for it | `TestCopySite`, `TestCopyWordPress`; the server checks |

### The way back

| Threat | Mitigation | Test |
|---|---|---|
| An order, a comment or a customer that the live site has got since is lost | What visitors make is in tables that are never compared nor written. In the others, only the rows go that somebody changed in the copy. Counts of sales and stock stay as the live site has them | `TestCopyChangesSort`; the lab (an order, a comment and a person since); the server checks (a comment and a person) |
| A new page of the copy takes the place of an order with the same number | The copy gives numbers of its own, well above those of the live site. If they meet all the same, the server sees by the row's own marks that it is something else, and brings nothing | The lab (a made-up order with the number of a new page) |
| Somebody's work on the live site is overwritten | What was changed on both sides is named, and refused unless it is ticked. It is looked at again right before, and what was changed in between stops all of it | The lab; `TestBringFromCopy` |
| Trials come along: test orders, the test mode of a payment plugin, *keep search engines away* | The first two kinds are never brought, and the third is in no database | `TestCopyChangesSort`; the lab (Stripe stays live) |
| A plugin believes that its tables are up to date, and breaks the shop | The versions that plugins note of their tables stay those of the live site. So they bring their tables up to date there themselves | `TestCopyChangesSort` |
| It breaks off in the middle: new files with old pages | The rows come in one transaction. If anything fails, the state from before comes back, whether the home page works or not | `TestWordPressPutBack` |
| A copy that somebody has broken into takes the intruder to the live site | Both belong to one project, and its code can write into both already. The list names each file, plugin and page that goes | None: see [known gaps](#known-gaps-accepted-for-now) |
| The names of plugins, files and pages do harm in the panel or in a script | They are cut and cleaned, and shown as text. Whatever is chosen has to look like a name of ours, one per line, and is only compared with what was found. The names of files come and go with a zero between them | `TestBringFromCopy` |
| The comparing keeps a server busy | It runs as the live site's project, in its limits, for 45 seconds at most, one for each project and four on a server. The databases do the work, and no table has to fit into the memory | `TestBringFromCopy` |
| Somebody brings changes who may only look | Comparing needs the right to read the project's hosting, and bringing that to change it. It is written into the log, with the copy's name and how many things | `TestWordPressServiceAccessRules`, `TestCopyWordPress` |

### Updates that are tried

For [ADR-0088](../adr/0088-updates-that-are-tried-first.md). The server looks at pages of a copy before and after an update, and once as an administrator.

| Threat | Mitigation | Test |
|---|---|---|
| A page is made so that whoever reads it fails, or keeps the agent busy | It is read with the reader of the comparison between servers: two megabytes at most, from one tag to the next, and nothing is built or run. At most 24 pages, 30 seconds each, and 120 styles and scripts | `TestLook`, `FuzzRead` |
| The site leads the agent, which is root, to other machines or to a service on the server | It only ever asks the web server, by the copy's own name. A way that leads to another name is noted and not gone. The paths come from the copy's code and are checked: a path of the site, without spaces or quotes | `TestLook`, `TestTryUpdates` (a page elsewhere) |
| The cookies of the administrator get out | They are made in the copy, and only the copy's database knows them: the live site does not take them. They end after six hours, lie in a file that root alone can read, and go with the copy | `TestTryUpdates` |
| Somebody makes the script run something with the name of a plugin, a version or a page | Each has to look like one. They go to the script by its environment, and are only compared there | `TestTryRefusals`, `TestCarefulUpdate` |
| The live site gets another version than the one that was tried, such as one that somebody has put in place of it an hour ago | Only the version that was tried is installed. If there is another one by now, the plugin stays as it is | `TestCarefulUpdate`; the lab |
| The live site breaks all the same | It is kept before, its home page and the pages from the copy are looked at, and it goes back by itself | `TestCarefulUpdate` |
| A tried update leaves things behind that fill the plan | What undo would put back in a copy goes with the copy. The copy itself goes before the live site is updated, and each minute the control plane looks for copies whose try is over | `TestCopyLeavesNothing`, `TestTryUpdates`, `TestLeftCopies` |
| Somebody gets more sites or databases than their plan has by trying updates all the time | There is one try at a time for a site, its copy cannot be chosen or named, and nobody is told that it is there. Its files count as all others do | `TestTryUpdates` (a plan that is full) |
| Somebody tries or makes updates who may only look | All of it needs the right to change the project's hosting, and is written into the log. What Innkeeper did by itself at night is there without a name | `TestWordPressServiceAccessRules`, `TestTryUpdates`, `TestTryAtNight` |
| A site's own words get into an email or the panel: the title of a page or a plugin | They are cleaned and cut by the agent, and shown as text | `TestTryUpdates` (the agent's), `TestTryAtNight` |
| At night, a broken or hostile site keeps the others waiting | It is noted first and asked then, once in a night, and its answer may take as long as any. Each server takes one site at a time | `TestTryAtNight` |

## Known gaps (accepted for now)

- **What was put into the copy's files goes to the live site with the plugin that it is in.** Somebody who had got into the copy only, by a hole that the live site has no longer, could come back this way. The nightly look for [harmful files](threat-note-web-files.md) goes over both.
- **Plugins do not hear of pages that came by rows.** WooCommerce, Yoast SEO and Elementor are told. Another one may show what it kept of the old page until somebody saves that.

- **A plugin that speaks with another service by itself does so in the copy, too**, when somebody uses it there: a newsletter, a stock system, a list of customers elsewhere. We cannot know them all. The guide says it, and WordPress tells each plugin that this is a copy (`WP_ENVIRONMENT_TYPE`).
- **A program that connects to a mail server on its own**, without WordPress and without `sendmail`, sends. Plugins do not do that when they use WordPress's function, which nearly all of them do.
- **The copy has the personal data of the live site's customers.** It is for the site's own people, on the same server and closed to others. Whoever opens it to everybody opens that as well. A copy without them comes with the previews of apps (slice 6 of [P6](../p6-plan.md)), which are for strangers' changes.
- **The code of the copy can read the live site's files**, as both belong to one project and one user. That is so for all sites of a project ([isolation](threat-note-isolation.md)).
- **Payment plugins change.** What decides their test mode was read in their code on 2027-01-02, and Stripe, PayPal, Mollie and WooPayments were asked in a copy which mode they are in. It has to be read again now and then.
- **Whoever changes the files of the copy can remove the plugin and the mark.** They are back within a minute. In between, the copy would act as the live site does.
