# Threat note: the app catalogue, WordPress and Laravel

This note covers P1's slice 8 ([ADR-0027](../adr/0027-app-catalogue-and-wordpress.md)): the catalogue and what it installs, and what the panel does with a site's WordPress. The apps then run as any other does: see [PHP sites](threat-note-php-sites.md), [web apps, workers and jobs](threat-note-processes.md) and [container apps](threat-note-containers.md). How a new app is closed to visitors is in the note on [the edge](threat-note-edge.md#sites-closed-to-visitors). It is listed for the external security audit.

## Assets

- **The servers**, on which the catalogue has software installed that Innkeeper did not write.
- **A new app, before its owner has it**: many make their first visitor the administrator.
- **The apps' passwords and keys**, and WordPress's administrators.
- **The sites' files and data**, which an update or its undoing replaces.
- **Other projects' data**: an app of the catalogue is no reason to trust a project more.

## Threats and mitigations

### The catalogue and what it downloads

| Threat | Mitigation | Test |
|---|---|---|
| Someone changes the catalogue, and with it what servers install | It is a part of the control plane, so only a release of Innkeeper changes it, with [what protects releases](threat-note-releases.md). There is no catalogue to fetch | `TestBuiltIn` |
| An app of the catalogue has the server run something | A manifest is data, and names no command. Its Compose file passes the same reader as people's own, which refuses the server's things. The two apps that are installed into a site are code in the agent, which the manifest only names | `TestLoad`, `TestLoadInstaller`; `container.sh container-attacks` |
| WP-CLI or Composer is replaced on the way, or on the server | The agent pins a release of each by its SHA-256, which was checked against the project's signature. The files are root's, and checked again before each installation | `TestEnsureTool`, `TestPinnedTools`; `laravel.sh catalogue-attacks` |
| WordPress is replaced on the way | It comes over HTTPS and is checked against WordPress's checksums. Those come from the same project, as it signs nothing | `wordpress.sh wordpress` |
| A package that Laravel uses is malicious | Composer gets them over HTTPS and refuses versions with known faults. They run as the project, in its cage, so they reach what is the project's. No package gets to run a script while it is installed | The lab |
| An app has the same password or key everywhere | Each is made for the one installation, from the system's random numbers | `TestValues`; `container.sh catalogue`, `wordpress.sh wordpress`, `laravel.sh laravel` |
| An app's passwords are read | The control plane seals them. For an app in a site, it forgets the database's password once the app is there. The only copy is then in the app's own settings, which the web server cannot read | `TestInstallWordPress`, `TestInstallLaravel`; `wordpress.sh wordpress`, `laravel.sh laravel` |

### Installing into a site

| Threat | Mitigation | Test |
|---|---|---|
| Visitors reach a half-installed app, or its installer | The app is prepared in a folder that is not served, and put in place in one step. The site is closed to visitors meanwhile | `wordpress.sh wordpress-watch` (Apache asked ten times a second); `TestLaravelCutShort` |
| The installation takes the place of someone's files | It goes only into a site with nothing but Innkeeper's first page, checked again as the app is put in place. For Laravel, nothing may be beside it either, and nothing is overwritten | `TestInstallationKeepsFiles`, `TestLaravelKeepsFiles` |
| The project swaps the prepared folder, or one in it, for a link, and so leads the agent, which is root, to change the server's files | The agent opens each folder without following links, and moves, owns and sets modes only through what it opened | `TestLaravelStorageLink`; the lab (a project that swaps the folder without a pause) |
| The project's own shell profile sends an installer to another folder, which it would empty | Each script goes to its folder itself, by its full path | `wordpress-changes.sh` (such a profile) |
| An installation takes the server's room or time | It runs in the project's slice, with its limits, and has 30 minutes | `TestInstallation` (the service) |

### WordPress in the panel

The panel reads and changes the WordPress of a site, and signs people in to it (decisions 6 to 8; [guide](../admin/wordpress.md)). All of it runs the site's own code, which may be hostile, or broken into.

| Threat | Mitigation | Test |
|---|---|---|
| The site's code reaches the server or another project while the agent reads or changes WordPress | It runs as the project's user, in its cage, its slice and its limits, never as root. The agent looks for WordPress itself without following links, and without running anything | `TestWordPressRead`, `TestWordPressReadProblems`, `TestWordPressUpdate` (the service) |
| The project's own shell profile, which runs first, sends the scripts to another folder, which they would empty, or prints into the answer | Each script goes to the site's folder itself, by its full path, and the agent reads only what comes after a random mark | `wordpress-changes.sh` (a profile that does both) |
| It hangs, floods the agent, or leaves programs behind | A site has 45 seconds, and 25 of them with its own code. At most 512 KiB are read. The whole scope is stopped at the end. One site per project and four per server are read at once, so that the agent's other requests go on | The lab (sites that hang, flood, and start programs that stay); `TestWordPressReadProblems` |
| What it says of itself does harm in the panel or on a command line | It is cut to length, and loses control and direction characters; the panel shows it as text. A plugin or theme whose name could be an option or a path gets no update, and the agent refuses such names | `TestWordPressRead`, `TestWordPressUpdateRefusals`, `TestClean`, `WordPressCard.test.tsx` |
| Someone signs in to a WordPress without the right to | A ticket is 32 random bytes and works once, for a minute, for one site and one administrator. The server keeps its SHA-256 only, in the project's home, so no other project can make or use one. Making one needs `hosting.manage` and is audited | `TestLoginPage` (used, late, made up, another site's, eight requests with one ticket); `wordpress-changes.sh wordpress-ticket` |
| The ticket is read on the way: in a log, a referrer or the browser's history | It is after the address's `#`, which browsers do not send. The page removes it from the address, and posts it to itself. It sends no referrer, and its policy allows its own script only, by hash, and no frame | `TestLoginPage`; `wordpress-changes.sh wordpress-ticket` (no log has it) |
| WordPress says that its dashboard is elsewhere, so that the ticket goes there | The control plane sends the browser to the site's own hosts only | `TestWordPressAddresses` |
| Signing in this way goes around a second factor | WordPress's own `wp_login` action runs, where plugins ask for one | `TestLoginPage` |
| The sign-in page is changed, by a project or a `.htaccess` file | It is root's, outside every site, and served by the virtual host itself | `TestSyncUbuntu`; `wordpress-changes.sh wordpress-ticket` |
| A visitor takes over a site while its copy is put back: without its database, WordPress offers its installer | Apache closes the site first, for every path, and only root can open it. If the copy cannot be put back, the site stays closed until WordPress has its settings and its tables again | `TestWordPressPutBack`, `TestWordPressUndo`; `wordpress-changes.sh wordpress-updated`; the lab (the installer asked for without a pause during three undos) |
| An undo takes back what belongs to another site | Only tables with the site's own prefix are copied, dropped and put back | The lab (another table in the same database) |
| The project leads the agent, as root, to delete files that are not its own when an old copy goes | The agent removes copies through a handle on the home that nothing leaves (`os.Root`) | `TestWordPressSweep` |

### Laravel

| Threat | Mitigation | Test |
|---|---|---|
| Visitors read the app's settings, code or logs | Only its folder `public` is the site's document root. The rest is beside it, where no address leads, and the web server's user cannot read it | `laravel.sh laravel` (addresses with `..` in every form; reading as the web server's user) |
| An error page shows the settings | A new app is set up for production, without debugging | `laravel.sh laravel` |
| An uploaded file runs as a program, or changes the web server's settings | Under `/storage`, files whose name has a PHP ending anywhere are refused, as are hidden files. `.htaccess` files have no effect there | `laravel.sh laravel` (six such files) |
| A link among the uploads, or in the place of their folder, leads out of it | Apache follows no link in homes ([ADR-0017](../adr/0017-web-server-file-access.md)). Laravel's own link is not needed: the site's settings lead `/storage` to the folder | `laravel.sh laravel` (links to files, to a folder and in the folder's place) |
| The rule for `/storage` publishes a file that the app keeps private | It serves only files that are in `storage/app/public`, which Laravel has for this. The app answers for everything else, private files with a signature included | `laravel.sh laravel` |

### Another project on the same server

| Threat | Mitigation | Test |
|---|---|---|
| It reads the apps' settings, WordPress's tickets, or the copy from before an update | All of them are in the project's home, which others cannot enter, or in folders of root's | `laravel.sh catalogue-attacks` (from outside its cage, with controls that the files are there) |
| It closes or opens someone's site, or changes the sign-in page that every PHP site has | They are root's. A project cannot change them either | `laravel.sh catalogue-attacks` |
| It starts another project's update or undoing | Only root starts these services | `laravel.sh catalogue-attacks` |

## Known gaps (accepted for now)

- **Whoever may manage a project may sign in to its WordPress as any of its administrators.** They can change its files and database already, so this gives them nothing new. The audit log says who did it; WordPress's own log says the administrator.
- **The copy from before an update is on the same server**, readable by the project, with the settings and the database in it. It is a way back, and no backup.
- **Each new Laravel gets the newest packages of its major version**, as Composer finds them that day. Nobody at Innkeeper has seen those versions. The same is true of WordPress's newest version, and of the container apps' images.
- **Uploads can hold HTML or SVG with scripts**, which browsers run as part of the site. That is so wherever Laravel is served as its documentation says. An app that takes files from strangers must check them.
- **Whoever manages a project can put a lock's key, a ticket or a password into a public place themselves.** Innkeeper protects them on their way, and from other projects.
