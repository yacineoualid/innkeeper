# P6 · From a change to a live site: the plan in slices

**Status**: accepted. The owner took the recommendations D1 to D9 on 2026-12-30.

Until now, whoever changes a site with Innkeeper changes the one that visitors see. An update to WordPress is tried on the live site, and put back if the first page breaks. An app is built where it runs, and stands still while it starts. P6 puts a place before that: a copy to try things on, a release that goes live only once it answers, and an address for each change that somebody proposes. The [development plan](02-development-plan.md#113-milestone-contents-and-exit-criteria) sets its scope and its exit:

> **Exit**: a push to a branch produces a preview URL in under 2 minutes for reference Next.js, Laravel and Django apps, and merging removes it.

We add one for the many who have no code of their own: *an update that breaks a WordPress site is found on its copy, and never reaches the site.*

The rules are those of the plans before: vertical slices, in order, each with its design first, its guide, its threat note where it is sensitive, and its checks on Ubuntu and AlmaLinux. Five are added:

- **Nothing goes live that has not answered.** And what was live before can come back with one click.
- **To build is to run the code of strangers.** Each package that an app needs may bring programs of its own. So whatever builds, builds in the project's cage and within its limits.
- **A copy disturbs nobody.** It sends no mail, runs no jobs, charges no card and is in no search engine, until somebody says otherwise.
- **It works without GitHub**, and without any other firm.
- **No server of ours is needed.** An installation of Innkeeper goes on if we are gone.

## What is there already

- Web apps can be [built with a click](adr/0025-process-apps-workers-and-cron-jobs.md), in the cage, with their output in the panel.
- Each site has an [address before its domain](admin/setup-and-settings.md), with a certificate for all such names if the host has a domain for it. Any site can be [locked](admin/app-catalogue.md) with a key.
- [WordPress](admin/wordpress.md) can be copied, updated, moved to another address and put back. P4 brought a [comparison of two sites](adr/0064-the-switch.md) that needs no browser on the server.
- [Container apps](admin/container-apps.md) run from images, and [programs of others](admin/programs.md) have keys and webhooks.

What is missing: a second copy of a site that belongs to the first, a new version *beside* the old one, and a way from Git to the server.

## Before P6 starts

- **P2, P3 and P4 come into `main`**, as for [P5](p5-plan.md#before-p5-starts). More than 250 pull requests lie one on top of the other. *On 2027-01-02, the owner had slice 1 begin before that, while the servers for the exit check of P1 were being rented. So its pull requests lie on top of the others, and wait as those do.*
- **For the owner**: a free account at GitHub and one at GitLab for the checks. Nothing else, and no more servers.

## Decisions

| # | Question | Decided as recommended |
|---|---|---|
| D1 | **P5 or P6 first**, once P2 to P4 are in `main`? (a) P6. (b) P5, as they are numbered. | **(a)**, unless the first hosts come with several servers. Everybody begins with one server, and P6 helps from the first day. P5 helps from the second server on. And a project that moves to another server (P5) has to take its copies and releases along. If they are there already, that is built once. So P6 becomes `v0.5`, and the rest of P5 `v0.6`. |
| D2 | **What comes first in P6?** (a) WordPress: copies, updates that are tried, known holes. (b) Deploys and previews, as the development plan has it. | **(a)**. By [one count](https://colorlib.com/wp/wordpress-statistics/), 38% of all websites run on WordPress. Those who look after them pay for this today: the updates that are tried on a copy are, for one, [sold for each installation](https://docs.plesk.com/en/wptoolkit/admin-guide-to-wp-toolkit/smart-updates-for-wordpress/). It is also the smaller half, as most parts are there. |
| D3 | **Where is an app built?** (a) On the project's own server, in its cage, with an allowance of memory for builds. (b) On servers that only build, as the development plan has it. (c) Elsewhere only, such as in GitHub's Actions. | **(a)**. It is fast enough ([measured](#how-long-a-build-takes)), and needs no second server. (b) can come once P5 is there and a host has builds that slow the others down. (c) works besides, for whoever wants it (slice 10). |
| D4 | **With what?** (a) With the programs that we have already, by the kind of app: npm, Composer, pip. With Podman, if there is a `Dockerfile`. (b) Railpack or buildpacks, which find out by themselves and make an image. | **(a)**. An image of a whole system for each release takes long and fills the disk. [Railpack](https://railpack.com/getting-started) needs a service that its guide starts as a privileged container, and [buildpacks](https://buildpacks.io/docs/for-app-developers/how-to/special-cases/build-on-podman/) want Docker's socket or Podman's. Neither belongs on a server with many customers. What Innkeeper guesses, it shows, and a small file in the code can say it instead. |
| D5 | **How does Innkeeper hear of a change?** (a) From GitHub by an app that each installation makes for itself, with one click. From GitLab, Forgejo and Gitea by a webhook and a key. From everybody else by `git push` straight to the server. (b) By one app of ours for all. | **(a)**. GitHub [has a way for it](https://docs.github.com/en/apps/sharing-github-apps/registering-a-github-app-from-a-manifest): a person confirms once, and the keys come back to the installation. With (b), a server of ours would see each push of everybody's customers. |
| D6 | **Whose changes get a preview, and where does it live?** (a) Those of people who may write to the repository. A stranger's waits for a click. Each preview is a small project of its own, without the secrets of the live one. (b) Everybody's, inside the same project. | **(a)**. A preview runs code that nobody has read yet. In the same project, it could read the live site's database. GitHub itself [gives a stranger's change no secrets](https://docs.github.com/en/actions/reference/security/securely-using-pull_request_target), and Dokploy, a similar program, [advises against previews for public repositories](https://docs.dokploy.com/docs/core/applications/preview-deployments). |
| D7 | **What data does a preview have?** (a) None, or what the app's own script puts there. A copy of the live data only if somebody asks for it, with names, addresses and passwords made unrecognisable. (b) Always a copy. | **(a)**. A copy of real customers in ten previews is ten places to lose them. A copy of a WordPress site (slice 1) is another matter: it is made by the site's own people, stays locked, and has to be like the site to be of use. |
| D8 | **How does Innkeeper know of holes in plugins?** (a) From the public CVE list. We make a small list for WordPress from it each day, and sign it as we do our releases. A host with a key of Wordfence's can add that. (b) From Wordfence, Patchstack or WPScan only. | **(a)**. Those three have the best lists, but do not let them be passed on, or want a contract ([why it waited](adr/0041-harmful-files-and-advice.md)). Patchstack and Wordfence also enter what they find into the CVE list, whose [licence](https://spdx.org/licenses/cve-tou.html) allows to copy it. It has the plugin and the versions in a form for programs. Some entries lack the plugin's short name, which we then have to look up. If we stopped making the list, each installation would still have the last one, and say how old it is. |
| D9 | **Paying by use**, such as traffic or hours of an app, which the development plan has here. (a) Later, once a host asks for it. (b) Now. | **(a)**. It is the riskiest part for the least gain: it goes into bills and books, and nobody has asked. A host can sell more space or more apps [by the piece](admin/products-and-prices.md) since P3. What each project uses is shown already. |

Releases are as before: `v0.5.0-alpha.1` and so on, after each slice.

### How long a build takes

Measured for this plan on 2026-12-30, in a container with 4 processors, with a good line. Each app is as its maker's own start gives it, and empty.

| | Time | Memory at most |
|---|---|---|
| Next.js 16: fetch the packages, and build | 14 seconds | 500 MB |
| The same, with its packages and its last build kept | 10 seconds | 670 MB |
| The build alone, with one processor | 11 seconds | 450 MB |
| Laravel: Composer's packages | 6 seconds | 70 MB |
| Laravel: its scripts and styles, with npm | 11 seconds | 350 MB |
| Django: its packages | 4 seconds | 70 MB |

So two minutes are enough, with room for apps that are not empty. Memory is what will be short: a small plan has 1 GB for everything. Dokploy [reckons with 1 to 2 GB](https://docs.dokploy.com/docs/core/installation) for a usual build. So a build gets an allowance of its own (slice 4).

## The slices

Sizes as before: **S** is about one pull request, **M** two or three, **L** four or more.

### 1. A copy of a WordPress site (M)

- **Copy**, on the WordPress card: files, database, and the address changed, in a site beside it. It takes about as long as a backup does.
- It is locked, and says on each page that it is a copy. It sends no mail, but shows what it would have sent. Its jobs rest. Payment plugins that we know are switched to their test mode, and the list says which we do not know.
- **Back to the live site**: only the files, such as a new theme, or chosen tables, or all. First it says what the live site has got since the copy was made: *3 orders, 12 comments*. They are never overwritten without a word. Before it, the site is kept, for the way back.
- *Built otherwise (2027-01-02): not tables go back, but the rows and files that were changed in the copy. What the live site has got since stays, always. Tables in the place of others would have broken a shop's next order ([ADR-0087](adr/0087-a-copy-of-a-wordpress-site.md), decision 11).*
- It counts towards the plan's sites and space.

### 2. Updates that are tried first (M)

- **On a copy, and then on the site.** The first pages and those that matter, such as the checkout, are compared before and after: the answer, the title, the text, what is missing, messages of PHP. If nothing is worse, the update goes to the live site. If something is, the site stays as it is, and the page shows what.
- **By itself, at night**, for whoever wants it. An email says what was done, or what was not and why.
- For whoever looks after many sites: all of them in one list, and one click.
- *Built (2027-01-02) but for that list, which comes with slice 3: it has to know the versions of all sites, and slice 3 gathers them for the known holes ([ADR-0088](adr/0088-updates-that-are-tried-first.md)).*

### 3. Known holes (M)

- Each WordPress site, plugin and theme on all servers, with its version, and whether [the list](#decisions) knows of a hole in it (D8). The console shows the worst first.
- The site's people get an email with what to do. If they allow it, the update that closes the hole is made in the next hour, tried first as in slice 2.
- No list is complete. The page says so, and from when it is.

*After this slice, a host no longer needs WP Toolkit.*
- *Built (2027-01-02), with the list of all WordPress sites and the one click for many that slice 2 left ([ADR-0089](adr/0089-known-holes-in-wordpress.md)). The list of holes is made every three hours, not once a day, and only once its workflow is in `main`.*

### 4. Releases (L)

- **Each version of an app has a folder of its own.** It is built there, while the old one goes on. What stays between versions, such as uploads and SQLite files, is kept apart and shown in each.
- **It goes live once it answers.** A web app's new version starts beside the old one, and gets the visitors when its check passes. The old one finishes what it has begun. For PHP and plain files, the site's folder changes in one step. Links cannot do that here, as our Apache [follows none](adr/0017-web-server-file-access.md).
- **Before that**, commands such as `php artisan migrate`. If one fails, nothing changes.
- **Back** to one of the last five, with one click. What a migration did to the database stays, and the page says so.
- The kinds: PHP with Composer, Laravel, Node.js, Next.js, Python with Django, and sites that are only built. Innkeeper proposes the commands, and `innkeeper.yaml` in the code can say them.
- **An allowance for builds** in each plan: so much memory, for so many minutes, and a few builds at once on a server.

### 5. From Git (L)

- **`git push` to the server**, over the SSH that each project has. It needs nobody else.
- **GitHub**, by an app of the installation's own (D5). **GitLab, Forgejo and Gitea**, by a webhook with a secret and a key that can only read.
- A branch is live, and each push to it becomes a release. The page shows the commit, who made it, how long it took, and its output while it runs. GitHub shows it, too.
- What brings a secret into the code by mistake is told, if we recognise it.

### 6. Previews (L)

- **Each proposed change gets an address**, such as `new-menu--shop.preview.example`, and a word about it where the change was proposed. When it is merged or closed, all of it goes. After some days without a visit, it sleeps, and then it goes.
- Each is a small project of its own (D6), with limits from the plan: how many, how large, and how much memory they all have together.
- Its database is empty, or filled by the app's own script, or a copy without names (D7). Its variables are its own. The live ones are not there, and the page says which are missing.
- **Staging** is a preview that stays, and what is on it can be made live as it is, without building it again.
- It is locked, if the project's people want that.

*After this slice, the exit of P6 is reached for Next.js, Laravel and Django.*

### 7. Containers from source (M)

- A `Dockerfile` in the code is built with Podman, as the project and in its limits. `build:` in a Compose file works, too.
- Compose apps get releases and previews as others do. A new version starts beside the old one, unless they share a volume. Then there is a short pause, and the page says so before.
- **One copy of an image for all projects that use it.** Today, each project has its own, and all customers of a server share Docker Hub's [limit of downloads](https://docs.docker.com/docker-hub/usage/pulls/). A host can say from which registries images may come.

### 8. What apps need besides (M)

- **Valkey** for a project, with a click: a small store in memory, which Redis's programs speak to. It is reached only from within the project, and its memory is part of the project's. WordPress can keep its objects there.
- **More languages**: Bun, Deno, Go and Ruby, as their makers publish them, with checked sums.

### 9. More in the catalogue (M)

- PHP: Joomla, Drupal, Nextcloud, Matomo, WooCommerce as a ready shop. Containers: n8n, Plausible, Metabase, Forgejo and others. Each one is installed, updated and removed in the checks, on both systems.
- What an app needs is said before: some want 2 GB.

### 10. By command, and from elsewhere (M)

- `ik deploy`, `ik logs`, `ik env` and `ik preview`, for customers, too. They sign in with their passkey in the browser.
- **A key that can only deploy** one project, for whoever builds elsewhere. Finished files or an image are handed over, and the rest goes as in slice 4. An example for GitHub's Actions and one for GitLab's.

### 11. The exit check, and v0.5 (M)

- A made-up GitHub and GitLab, which answer as their documentation says, on the checks' own machine. A push, a preview in under two minutes for each of the three apps, a merge, and all of it gone. Once by hand with the real ones.
- A stranger's change that tries to read the live database, the server and the other previews.
- A WordPress shop, a plugin whose new version breaks the checkout, and a night in which nothing bad reaches the site.
- The guides: *Your site without a risk*, for those with WordPress, and *From Git to live*.

*After this slice, both of P6's promises are kept.*

## What this changed in the development plan

| Before | Now | Why |
|---|---|---|
| Servers that build | The project's own server | D3 |
| Pictures of pages, compared | What is on them, compared | It is there since P4, and needs no browser on the server |
| Bitbucket | Not at first | `git push` and a key work with it, too |
| Paying by use | Later | D9 |
| P5 before P6 | P6 first | D1 |

## What comes later

| What | When |
|---|---|
| Servers that only build | Once P5 is there, and a host needs them |
| Paying by use (D9) | Once a host asks |
| Rules that shield a hole before there is an update | Once a source for them may be used. Until then, the [filter for attacks](admin/site-rules.md) helps with the usual ones |
| Staging and tried updates for Joomla, Drupal and others | Once hosts ask. Slices 4 to 6 hold for any code |
| Apps that sleep until somebody comes | Once somebody asks. Previews do |
| WordPress in many languages of one network (multisite) | Once somebody asks. The card says today that it cannot move one |

## Risks

- **The pile**, as in [P5](p5-plan.md#risks). P6 needs less of what is in it, but it changes sites, apps and WordPress, which are in there. What helps most is still `v0.1.0`, and then P2 to P4 in their order.
- **From the copy to the live site.** A shop goes on selling while its owner tries a new theme. Whoever writes the copy's database over the live one loses orders. So this is the part of slice 1 that needs the most care: it counts what is new, and says it.
- **Strangers' code** is what previews are for. The cage was [tried against that](security/threat-note-isolation.md), but previews ask for it by design. The person from outside who looks before `v0.3.0` should look again.
- **Memory on small servers.** Three builds at once can take what the sites need. So builds wait for each other, and have an allowance that ends.
- **GitHub changes its ways.** `git push` to the server stays as the way that depends on nobody.
- **It could grow without end.** Whole companies do nothing else. We build what a small host's customers need, and measure it by the two sentences of the exit.
- **Review time** stays the pace-setter.
