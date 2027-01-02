# Threat note: copies of WordPress sites

**Date**: 2027-01-02. **Covers**: making a copy of a WordPress site, what holds the copy back, the mail that it would have sent, and removing it ([ADR-0087](../adr/0087-a-copy-of-a-wordpress-site.md), decisions 1 to 10 and 15; `internal/agent/wordpress-copy.sh`, `internal/agent/wordpresscopies.go`, `internal/agent/webstack/copy.php`, `address.php` and `copy-settings.php`, `internal/hosting/wordpresscopies.go`, `internal/sendmail/hold.go`). The way back to the live site comes with the next pull request, and its threats with it. What the panel does with a WordPress besides is in the note on [the app catalogue](threat-note-app-catalogue.md#wordpress-in-the-panel), and what a project can do on a server in the one on [isolation](threat-note-isolation.md). It is listed for the external security audit.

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
| It sends mail to the live site's customers | The plugin that the server puts there has WordPress's function for mail before any other plugin, and keeps what would go out. The server's own `sendmail` holds the mail of every program that runs in the copy's folder, or was started by it. The agent looks each minute whether the plugin and the mark are there. The copy is not finished without them | `TestCopyHook`, `TestCopyOf`, `TestHold`, `TestCopySite`; the lab |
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
| Removing a copy removes something else | Only the folder that was made for it, if it is still in the usual place, and only the database and the user that were made for it | `TestCopySite`, `TestCopyWordPress` |

## Known gaps (accepted for now)

- **A plugin that speaks with another service by itself does so in the copy, too**, when somebody uses it there: a newsletter, a stock system, a list of customers elsewhere. We cannot know them all. The guide says it, and WordPress tells each plugin that this is a copy (`WP_ENVIRONMENT_TYPE`).
- **A program that connects to a mail server on its own**, without WordPress and without `sendmail`, sends. Plugins do not do that when they use WordPress's function, which nearly all of them do.
- **The copy has the personal data of the live site's customers.** It is for the site's own people, on the same server and closed to others. Whoever opens it to everybody opens that as well. A copy without them comes with the previews of apps (slice 6 of [P6](../p6-plan.md)), which are for strangers' changes.
- **The code of the copy can read the live site's files**, as both belong to one project and one user. That is so for all sites of a project ([isolation](threat-note-isolation.md)).
- **Payment plugins change.** What decides their test mode was read in their code on 2027-01-02, and Stripe, PayPal, Mollie and WooPayments were asked in a copy which mode they are in. It has to be read again now and then.
- **Whoever changes the files of the copy can remove the plugin and the mark.** They are back within a minute. In between, the copy would act as the live site does.
