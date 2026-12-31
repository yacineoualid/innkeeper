# Adding a site

**Add a site** is on the first page of a project and under **Sites**. It asks two questions: what the site shall be, and where people find it. It works out the rest ([ADR-0081](../adr/0081-adding-something.md)). Then one sees it being made, which takes about a minute, and at the end the light in the door comes on.

[Find or do](find-or-do.md) gets there too: type `site events`, and the page opens with the name in it.

## What shall it be?

| | What it is |
|---|---|
| **WordPress** | A website that one writes and changes in the browser: [more](app-catalogue.md#wordpress) |
| **A shop** | WordPress with [WooCommerce](https://woocommerce.com) in it: [more](#a-shop) |
| **Files of my own** | Pages that somebody made themselves, or PHP, as a folder or a ZIP file: [more](#files-of-ones-own) |
| **I have a site elsewhere** | It comes here with its mail and its databases: [how that goes](moving-here.md#8-customers-bring-their-sites-themselves), if the project is empty. The staff do it under [Moves](moving-here.md) |
| **Something else** | The other apps of [the catalogue](app-catalogue.md), and **An app that runs here**, if the project has [an app](processes.md) or [a container app](container-apps.md) |

## Where shall people find it?

- **A name before your domain**, such as `events`, if the domain's DNS is [here](domains.md), or another site of the project has it. Leave it empty for the domain itself. The record comes by itself.
- **Use a domain that I have elsewhere**: enter it, with or without `https://`. It leads to its old place until somebody changes that. Once the site is there, the page has the lines to change, each with a button to copy it, and an email with them for whoever looks after the domain. It looks every minute whether the domain leads here by now.
- **Take a new domain**: [order one](selling-domains.md), if you sell them.
- **Decide later**: the site gets [an address of yours for now](setup-and-settings.md#addresses-for-new-sites).

While one types, the page says what would become of the name: that it is free, that it leads elsewhere, that one of the project's own sites has it, or why it cannot be. If somebody else has it, that is all it says. Nothing is kept of the look.

## More

What the page has worked out stands under **More**, and can be changed there:

| For | It is worked out |
|---|---|
| WordPress and shops | The **title** from the name, the **language** from the browser, **your name in it** from your email address and never *admin*, and that **it writes to** you |
| Files | The newest **PHP version** that is recommended, which plain pages can have too, and the **folder**, `sites/<name>/public`. Any other will do, such as `public_html` |
| Laravel | A **queue worker** and the **scheduler** |
| All | The **site name**, by which it goes in the panel and in its folder: 3 to 32 small letters, digits and hyphens. And whether **www.** leads to it as well |

## It is being made

A step gets its check once the server says that it is done:

1. **A place of its own**: its server has it.
2. **Its address** leads here.
3. **WordPress**, or another app, is installed, and runs.
4. **A certificate**. The server asks the site itself for its first page, so that nobody has to come first. It does so only once the domain leads here.
5. **Open to everybody**. Until then, visitors read that it is being set up.

Nobody has to wait: it goes on when the page is closed, and the site's page shows how far it is. If it fails, the page says why, with **Try again** and **Remove the site**.

An app such as Ghost stays closed until somebody has [made the first account in it](app-catalogue.md#installing-a-container-app).

## A shop

It is a WordPress with WooCommerce in it, in its language. The front page is the one with the goods.

**Visitors read that it is not open yet**, until its owner opens it in WooCommerce. Its first questions there are the country and the currency, and how people pay.

WooCommerce comes from WordPress.org, as it is on that day, and its files are compared with the checksums there. The site takes about 230 MB. Its [updates](wordpress.md#updates) are those of every plugin.

## Files of one's own

First the site gets its place. Then one drops a folder or a ZIP file on the page, or chooses one. Of a folder, the browser makes a ZIP file. It is sent to the project, and the site's server unpacks it there.

- **The first page** is found by itself: `index.html`, `index.htm` or `index.php`, in the folder that is the least deep. That folder becomes what visitors see, whatever it is called.
- **What lies beside that folder** goes beside it here too, into `sites/<name>`, where no visitor gets it. So a Laravel works, and nobody reads its `.env`. The page names what is there.
- **Left out** is what wants to go elsewhere, such as links and paths that lead out, and the folder `.git`, which has all that ever was in the project.
- **All or nothing**: if something is wrong with the file, the site is as it was.
- **At most** 4 GB to send, 50,000 files, and 20 GB unpacked. The project's disk space counts besides. For more, use [SFTP](ssh-and-files.md).

It goes into a site only as long as nothing is in it. Later, change files in the [file manager](ssh-and-files.md#the-file-manager) or over SFTP. Whoever closes the page before bringing their files finds the place for them on the site's own page.

The file goes away once it is unpacked. One that nobody unpacks, because the page was closed at the wrong moment, is taken away a day later at the earliest, when somebody next brings files into the project.

## If the plan is full

Then the page says so before anybody types anything. It shows the next [plan](plans.md) that has room, with its price and what is to pay for the rest of the month. Whoever may order changes to it with one click. Or they make room: the page lists the sites, those first that hardly anybody opens. What is removed can be had back for 30 days.

The staff are led to the project's plan.

## In the log

`hosting.site_created` and `hosting.app_installed` as before, and `hosting.site_filled` for files that were brought into a new site. The project's upload is in the log as `hosting.file_uploaded`.
