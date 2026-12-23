# Testing

Innkeeper's tests come in four layers. The first two run on every pull request. The other two need a real system, so they run in the **server checks** ([ADR-0019](adr/0019-server-checks-on-ci-runners.md)).

| Layer | Where | How to run it |
|---|---|---|
| Unit tests | Go packages, web packages | `make test` |
| Database tests | Go packages that use `storetest` | `make test` with `INNKEEPER_TEST_DATABASE_URL` set ([CONTRIBUTING](../CONTRIBUTING.md)) |
| Real-system tests | `TestRealAccount` in `internal/agent` | as root on a throwaway machine: `sudo INNKEEPER_TEST_SYSTEM=1 go test -run TestRealAccount ./internal/agent` |
| Browser test | `web/e2e` | against an installed Innkeeper; see below |

## Server checks

The **Server checks** workflow (`.github/workflows/server-checks.yml`) installs the packages built from a commit on real systems and checks them:

- **Ubuntu 24.04**, on a GitHub runner;
- **AlmaLinux 9**, in a virtual machine on a runner, with SELinux enforcing.

On each it turns on a firewall first (ufw on Ubuntu, firewalld on AlmaLinux), so that the installer opens its port in it as on a real server. Then it runs the installer twice (an install, then an upgrade), the real-system tests, the browser test, an ACME check of the edge, and the static-file and isolation spikes.

Before it installs anything, `server.sh install` starts a small SMTP relay for the control plane's emails (`mail.sh`), whose certificate authority the server then trusts. As nobody is written to at night, it also gives the control plane a time zone in which it is noon.

The edge gets its certificates from [Pebble](https://github.com/letsencrypt/pebble), Let's Encrypt's test CA, run on the server. Before the browser test, `server.sh pebble` starts it, points the edge at it, puts setup's public IPv4 address (`192.0.2.10`) on the loopback interface and maps the browser test's site domains and the database tools' host (`db.192-0-2-10.sslip.io`) to it in `/etc/hosts`. It also makes sure OpenSSH's server is installed and running, for the SSH checks. So the panel's DNS check finds them pointing at the server, and Pebble's challenges reach the edge through a real challenge on port 80 or 443. After the browser test, the ACME check gives the edge a backend route of its own: it must serve it over HTTPS, while a host outside its routing table gets no certificate.

It runs on request, every Monday, and for pull requests and pushes to `main` that change the agent, the installer and packaging, setup, the spikes or the checks. To run it by hand, open **Actions**, then **Server checks**, then **Run workflow**.

### Reading the results

- The run's **summary** has one section per system: the operating system and kernel, the services and how well systemd sandboxes them, and SELinux or AppArmor denials. The spike reports follow. Each report is also printed in its job's log, and a failed AlmaLinux job prints the machine's journal, SELinux denials and serial console there.
- The runners have 2 CPUs, so the spikes' races and latencies are a guide only.
- Each job keeps its files as an artefact for 14 to 30 days:
  - the installer's logs and the journal of the services;
  - the browser test's report, with screenshots and a trace of any test that failed (open it with `pnpm exec playwright show-trace`);
  - the spike reports;
  - for AlmaLinux, the machine's serial console.
- If the AlmaLinux job warns that the runner has no KVM, it checked nothing.

## The browser test

`web/e2e/tests/first-server.spec.ts` is the P0 exit check (plan §11.3) on a freshly installed server. It:

1. creates the first administrator with a passkey (a virtual authenticator in Chromium);
2. saves every step of the setup wizard and finishes it;
3. signs out, then signs in with the passkey;
4. creates a hosting account with limits;
5. runs commands as the account through the installed ik-cage, and checks what it sees: its own home only, a three-line `/etc/passwd`, no `/etc/shadow`, no FIFOs, only the cage's processes;
6. creates a static site with a domain and its `www.` alias in the panel (ADR-0020), waits for it to be ready, and checks where its domains point;
7. on the server, checks the site's document root, fetches it through the edge over HTTPS with a certificate from Pebble, writes the account's own page and fetches it, and follows the `www.` redirect;
8. runs the static-file spike's attacks against the edge, as the account (ADR-0017): links to another account's secret (absolute, relative and through a directory), a FIFO, and swap races that exchange a harmless file with a link to the secret or with a FIFO thousands of times while the edge is asked for it. The edge must serve none of the secret and answer every request. A control first checks that the edge's user can read the secret directly, so the attacks are real;
9. creates a PHP site with its domain, waits while the agent installs Apache and PHP, and checks them on the server ([Apache and PHP](admin/apache-and-php.md)): Apache only on `127.0.0.1:8008`, ports 80 and 443 the edge's alone, the firewall rule letting in the edge and refusing the account, `/home` in Apache's namespace without links, no CGI, SSI, Lua or status modules, PHP-FPM of the site's version, and the distribution's own PHP-FPM service masked. Then it fetches a page the account wrote through the edge over HTTPS: PHP runs as the account, sees only its own home, cannot read `/etc/shadow` or make a FIFO, keeps sessions in `~/.php`, and sees HTTPS; its master runs in the account's slice, its socket is Apache's group's only, and a cold start through the socket is timed. On AlmaLinux, the master runs in `unconfined_service_t` and the site's files are `httpd_user_content_t`. The panel then shows that request in the site's access log, which the control plane asks the agent for ([ADR-0022](adr/0022-agent-requests.md)). Then it creates a second project with a PHP site, and from the first project's `.htaccess`, through the edge, tries to reach the second project's PHP: `SetHandler` to its socket with `ProxyFCGISetEnvIf SCRIPT_FILENAME` (also within `<If>` sections), `RewriteRule` with `[H=…]` and `[P]`, and `PHP_ADMIN_VALUE`. It also tries the static-file spike's links against Apache: a link to the other project's secret, a `.htaccess` that is a link, and a link-swap race. None may run the other project's page or show its secret; controls first check that the page needs its password and that Apache serves the secret on its own site;
10. creates a MariaDB database with its user in the panel, reads the password shown once, and checks MariaDB on the server ([Databases](admin/databases.md)): MariaDB 11.4 from MariaDB's repository, listening on loopback only, Innkeeper's settings, `root` by the socket only, no anonymous user or `test` database, and the user's grant written escaped. A PHP page of the project writes to the database over the socket and loopback, through the edge, and the panel shows the database's size. Then it makes a third project whose name extends the first's, with a database that a plainly written grant would match, and tries, as the first project's user: that database (over the socket and loopback), `SHOW DATABASES`, the `mysql` database, a new database, `INTO OUTFILE`, `LOAD DATA LOCAL`, `LOAD_FILE`, granting to others, and a 21st connection. A control first checks that root reads the other database. It does the same for a PostgreSQL database: the sites' cluster on port 5433 on loopback, PUBLIC kept out of `postgres` and `template1`, the database owned by a role that cannot log in, the PHP site writing over the socket and loopback, with what it makes owned by the database; then, as the first project's user, the other project's database, `postgres` and `template1` (over the socket and loopback), `SET ROLE`, `COPY` to a file and from a program, `pg_read_file`, new databases and roles, changing its own role, and a 21st connection. Then it opens phpMyAdmin and Adminer from the panel, catches the new tab's URL before the browser uses its ticket, and walks the sign-on with it through the edge: the ticket signs in once as a temporary user on the project's databases, a second use is refused, the tools' internal files and phpMyAdmin's `setup` pages are not served, Adminer reaches no other server, driver or user, and the tools run as their own user, away from homes, from root's files. When the project is removed, its databases and users go too, in both engines;
11. adds an SSH key to the project in the panel, with a passkey, from a key pair that the server made, and logs in with it (ADR-0024, `ssh.sh`). A command and a login with a terminal run in the cage, with bash: its home alone, the second project's file absent, a three-line `/etc/passwd`, no `/etc/shadow`, `mkfifo` refused. SFTP uploads and downloads, and links to `/etc/shadow` and to the second project's file lead nowhere; with sshd set to `internal-sftp` (through `sshd -i`), SFTP still runs in the cage. A password, a key the account placed in its home, forwarding and the key for the second project are refused. The session is in the account's slice, and its systemd user manager is masked and not running. The checks also read sshd's settings for the account and for root, and the keys file;
12. opens the terminal in the panel, types a command, and reads its reply: bash in the cage, the account's home alone, the second project's absent (ADR-0024, decision 5);
13. opens the file manager in the panel, goes to the static site's folder by its shortcut, makes a file, types into it in the editor and saves it. On the server, the file is the account's, in the web servers' group, `0644`, with what was typed and no temporary file beside it, and the edge serves it. Then it deletes the file in the panel, and the edge answers 404. It uploads an HTML page into the same folder, checks it the same way on the server and through the edge, downloads it (an attachment with the same bytes, the panel's page staying where it was) and deletes it. Then it attacks the file API with the panel's own session: paths out of the home are refused; a download link fails without the session and on a second use, and comes with `nosniff` and a `sandbox` CSP. `files.sh files-plant` puts a secret in the second project's home and lets everyone through it, with a control showing that the first project's user reads it outside its cage, and has that user make links to the second home, to the secret, to `/etc` and `/etc/shadow`. Every list, read, save, upload, new folder, rename, permission change and download through them fails without the secret; deleting the link to the second home deletes the link only, and `files.sh files-check` finds the second home, the secret and `/etc/shadow` as they were (ADR-0024, decision 6);
14. creates a Node.js web app in the panel, with a secret in the project's environment, builds it with **Build and restart**, and serves it on a domain of its own (an App site) and at `/api` of the static site ([ADR-0025](adr/0025-process-apps-workers-and-cron-jobs.md), `process.sh`). The server downloads Node.js on first use. On the server, the app runs as the account, in its slice and cage, sees its own home alone and got its secret, which no unit and no command line holds; through the edge it answers over HTTPS and echoes over a WebSocket, on both addresses, and is back after a crash. Its health check passes only for a domain that it serves; made to fail, it shows the app **Degraded**. Then a Python app that listens on every address, a PHP worker whose output the panel shows, a job that runs each minute and by hand, and one that is ended at its time limit;
15. attacks these as the second project, outside its cage (`process.sh process-attacks`): connecting to the apps' ports on every address of the server, with controls showing that root and the project itself get in; reading the secret from its file and from every process's environment; stopping, killing and restarting the app's service; and, once the app is killed, taking its port with twelve processes that each try a thousand times a second (`squat.py`). A control shows that they get the port. The edge must never answer with their page, the app must have its port back within 100 seconds, and the second project's programs must go on afterwards;
16. starts a process in the account's slice and changes the limits;
17. pastes a Compose file in the panel, with nginx, PostgreSQL, a secret, a volume and a folder of the project's, and serves it on a domain of its own and at `/box` of the static site ([ADR-0026](adr/0026-compose-apps.md), `container.sh`). The server installs Podman on first use and downloads the images. On the server, every process of the containers is the account's or of its range of IDs, in its slice. In the container, `mkfifo`, a mount, a user namespace and a kernel setting are refused, there is nothing of the server's or of other projects, and the panel's port on the server's loopback cannot be reached. The secret and the container's command are in no unit, the database keeps its data over a restart, and the web server comes back after ten starts that are killed at a random moment. Then the test updates the images, and sends 24 files to the API that ask for the server's own things, each of which must be refused;
18. attacks it: the project's own code, from its cage and from its PHP site, looks for the containers and for Podman's storage; links to `/etc`, to the second project's home, to the storage and to the project's sites take the place of the app's folder; and the second project, outside its cage, tries the port, the storage, the secret, the command, the service, and taking the port as the container is killed, as in step 15;
19. installs Umami from the app catalogue in the panel, on a domain of its own ([ADR-0027](adr/0027-app-catalogue-and-wordpress.md), `container.sh catalogue`). Its site is closed to visitors: a second browser takes the key from the panel's button, waits until the app has started and reaches its sign-in page. On the server, visitors get nothing of it, another key does not open it, the key is in no file or log, and the app's keys and its database's password are its own. **Open to everyone** then opens it. Last, the test removes it with its site and its data, and checks that nothing is left;
20. installs WordPress from the app catalogue in the panel (`wordpress.sh`). One is given up half-way, and nothing of it may be left, its database included. For the other, the check asks Apache itself, past the edge's closed page, ten times a second from the start to the end: the site may only ever be the new site's page and then WordPress, never the installer. Then WordPress must answer in its language, store an upload, and have the only copy of its database's password;
21. signs in to that WordPress from the panel ([guide](admin/wordpress.md), `wordpress-changes.sh`): a second browser opens the address that the panel's button gives, and is on the dashboard as the administrator. The same address then signs nobody in, nor does a ticket that is late, made up or another project's, and no log has it;
22. makes that WordPress old and moves it to another address, on the server. The panel then moves it to the site's address, with the links in a post; updates it from WordPress 7.1 to the newest, with a plugin; and puts it back, which takes away a post written since. Closed at the web server, as it is meanwhile, it answers 503 for every path. Last, a trap makes the site fail with any other version than 7.1: the update must put the site back by itself;
23. installs Laravel from the app catalogue in the panel, with its queue worker and its scheduler (`laravel.sh`). On the server, it must be set up for production, with its settings and code out of the web server's reach. An upload is served at `/storage`; programs, settings and links among the uploads are not, nor is `/etc` when a link to it takes their folder's place. A private file is served with its signature only. The worker must do a job, and the scheduler a task. Then the second project, outside its cage, attacks what the catalogue's apps keep: their settings, WordPress's copy and tickets, and the files with which the agent closes sites and signs people in;
24. chooses a directory for backups in Settings, where one in the projects' homes is refused, and backs the project up from its page ([guide](admin/backups.md), `backup.sh`). On the server, the repository must be encrypted and the backup user's own, and nothing secret may stay behind. It must have each of the project's MariaDB and PostgreSQL databases, and the volumes of its containers. Then two programs of the project write to SQLite databases as fast as they can while it is backed up four times: the project must stand still each time, and no database may be damaged in a backup, though those that are copied without the pause are. It must go on at once when its backup is killed during the pause, and after ten seconds when the backup hangs. Then the project swaps a folder for links while it is backed up again and again, for half a minute: to the second project's files, and to the secrets of the backup service itself. No backup may have any of them, and those that hold all of the project's own files prove that the check looked at the right place. Last, the second project puts links where its containers' volumes would be, to the first one's;
25. puts parts of that backup back from the panel (`restore.sh`). First a WordPress and its database, in place, after files were deleted, changed and added and its posts removed. While that runs, the check restarts the agent and asks the site for its pages again and again: nobody may ever be offered WordPress's installer. Then every file, owner and mode, and every post, must be as it was, and nothing newer may be left. Next a site and a PostgreSQL database, beside what is there. Then a container app whose PostgreSQL lost a table: its volume is put back in place, the app must run again with that table and nothing newer, and its files must belong to the same users inside the container. Last, the project swaps the site's folder for a link to the second project's while it is put back in place three times: nothing of the other's may change;
26. downloads from that backup: a PostgreSQL and a MariaDB database as SQL, a site's folder and a volume as ZIP archives, and one file. A link without the session gives nothing, and paths out of the home are refused;
27. adds an email relay in Settings, `relay.py` on the server, first with a wrong password, and sends a test email. Then it takes the directory with the backups away, as if its disk were not mounted, and backs the project up: that must fail, the email to the administrator must say why, and so must the console's Overview. Nothing may be written to the empty directory. With the directory back, another backup must work, and an email must say that all is well again. The relay's password may be neither in the journal nor in the database;
28. removes the account while its processes, apps and containers run, and checks that its site left the edge's routing table and that no unit, file, mount, ID or port rule of them is left. Its backups stay.

Its settings come from the environment:

| Variable | Meaning |
|---|---|
| `IK_SETUP_URL` | The setup link that the installer printed. The panel's address is taken from it. |
| `IK_SYSTEM_CHECK` | The command that runs `test/server/account.sh` on the server, such as `sudo /path/to/test/server/account.sh`. Without it, the test checks only what the browser shows. With it, run `server.sh pebble` on the server first. |
| `IK_ACCOUNT_STATE` | The state a new account should reach: `Ready` by default, `Degraded` on a machine without systemd. |
| `IK_EDGE_STATE` | The state the server's edge should show on the Servers page: `Ready` by default, `Failed` where `innkeeper-edge` does not run. |
| `IK_CHROMIUM` | A Chromium to use instead of the one Playwright installs. |

### On a test server

On a disposable server with a checkout and the packages from `make package` (with a `SHA256SUMS` file next to them):

```bash
sudo test/server/server.sh install dist
```

It prints the setup link last. Then start Pebble and point the site's domains at the server, with Pebble built as the workflow builds it (`dist/tools/pebble` and `dist/tools/pebble-certs/`):

```bash
sudo test/server/server.sh pebble dist/tools
```

The panel listens on the server's `127.0.0.1:8443`, so on your computer, open a tunnel first:

```bash
ssh -L 8443:localhost:8443 root@SERVER
```

Then run the test from your checkout on your computer, with the path of the checkout on the server in `IK_SYSTEM_CHECK`:

```bash
IK_SETUP_URL='http://localhost:8443/setup#token=…' IK_SYSTEM_CHECK='ssh root@SERVER /root/innkeeper/test/server/account.sh' make e2e
```

The first time, install the browser with `corepack pnpm --filter @innkeeper/e2e exec playwright install chromium`.

Afterwards, `sudo test/server/server.sh report` prints the same summary as the workflow.

### In a container, under a systemd of its own

A container without systemd can still run most of the server checks, if its root may make namespaces: start `systemd` as PID 1 of new mount, PID, network, UTS, IPC and cgroup namespaces, with overlays over `/etc`, `/var`, `/usr`, `/home` and `/opt` so that the container itself does not change, then run the workflow's steps in them. Keep the container's own network namespace if the server must install PHP, MariaDB or Node.js, which it downloads; behind a proxy, give it to apt (`Acquire::https::Proxy`) and to the agent (`HTTPS_PROXY` in a drop-in of `innkeeperd.service`). Remove the distribution's Apache, PHP, MariaDB and PostgreSQL from the copy first, so that the server installs its own. For AlmaLinux on another distribution, build a root file system with `dnf --installroot` from an official AlmaLinux image, with AlmaLinux's own `systemd`, and make an overlay of it the root (`pivot_root`). Claude did so on 2026-12-22, when GitHub's runners were not available. For container apps, make the root mount shared (`mount --make-rshared /`), put a tmpfs on `/home/.innkeeper`, as Podman's overlays cannot lie on another overlay, and see that everyone may open `/dev/net/tun` and that the copy has a name server. The clock is not the copy's own: do not change it there. What needs another kernel, SELinux, AppArmor, a firewall or cgroup limits stays for the runners: leave out *applies new limits* (`--grep-invert`) where the container has no cgroup v2 controllers.

### In the development container

Without systemd, accounts end up **Degraded** and `account.sh` cannot run. The browser part still works: build with `make build-webui`, then run `dist/linux_amd64/innkeeper-core` on a fresh database with `--env-file= --public-url http://localhost:8443` and a key file of its own. Store the answers with `innkeeper-core setup-answers --file test/server/setup.yaml`, join an agent run as root, and run the test with `IK_ACCOUNT_STATE=Degraded`, `IK_EDGE_STATE=Failed` and no `IK_SYSTEM_CHECK`.

## The scripts

| Script | Runs on | What it does |
|---|---|---|
| `test/server/server.sh` | the server, as root | `install`, `upgrade`, `pebble`, `acme`, `report` and `logs` |
| `test/server/account.sh` | the server, as root | checks a hosting account: `present`, `cage`, `start`, `limits`, `absent`; its sites through `site.sh`, its databases through `database.sh`, its processes through `process.sh` and its containers through `container.sh` |
| `test/server/site.sh` | the server, as root | checks an account's sites: `site` (served through the edge), `links` (the attacks), `unserved`, and `webstack` (Apache and PHP), `php` (a PHP site and its sandbox), and `attacks` (another project's `.htaccess` and links against a PHP site) |
| `test/server/database.sh` | the server, as root | checks an account's databases: `mariadb` (MariaDB as Innkeeper sets it up, and the PHP site writing to its database), `mariadb-attacks` (the account's user against another account's database and the server), the same two for PostgreSQL (`postgres`, `postgres-attacks`), `tools` (phpMyAdmin's or Adminer's sign-on through the edge, with the panel's link, and how the tools run), and `databases-gone` |
| `test/server/ssh.sh` | the server, as root | an account's SSH and SFTP: `ssh-key` (a key pair for the checks) and `ssh` (logins through the cage, and what must be refused) |
| `test/server/process.sh` | the server, as root | an account's web apps, workers and jobs: `process-files` (the checks' programs), `process` (a Node.js app, its sandbox, its secret, and the edge), `process-health`, `process-attacks` (another account against the apps' ports and secrets, with `squat.py`) and `process-gone` |
| `test/server/container.sh` | the server, as root | an account's container app: `container-files` (its page), `container` (its users, what a container sees and may do, its secret, the edge, its data over a restart), `container-attacks` (the project's own code, links in its folder, and another account, with `squat.py`), `container-gone`, and `catalogue`, `catalogue-open` and `catalogue-gone` (an app from the catalogue: closed to visitors, open, removed) |
| `test/server/wordpress.sh` | the server, as root | WordPress from the app catalogue: `wordpress-watch` (what the site is from the start of the installation to its end), `wordpress` (served, its files' owners and modes, uploads, its password in no other place), `wordpress-gone` (one that was given up) |
| `test/server/restore.sh` | the server, as root | backups put back: `restore-change` (spoils a WordPress), `restore-watch` (what visitors meet meanwhile, with the agent restarted), `restore-back` (all is as it was), `restore-beside` (files and a database next to what is there), `restore-swap` (a folder swapped for a link meanwhile), and `restore-app-change` and `restore-app-back` (the database of a container app) |
| `test/server/mail.sh`, `relay.py` | the server, as root | the control plane's emails: `relay` (starts a small SMTP relay with STARTTLS and a password, before the installation) and `mail` (an email that it got, and where the password must not be) |
| `test/server/backup.sh` | the server, as root | a project's backups: `backup` (its repository, what stays on the server, the service's rights, and files, databases and volumes read back by hand), `backup-busy` (a project that writes all the time, a backup that is killed and one that hangs), `backup-attacks` (links and FIFOs swapped in while a backup runs) `backup-gone` (what is left when the project is removed), and `backup-place-away` and `backup-place-back` (its directory, as if the disk were not mounted) |
| `test/server/squat.sh` | sourced by `process.sh` and `container.sh` | another account's twelve processes against an app's port |
| `test/server/vm.sh` | the runner | boots the AlmaLinux 9 machine, runs commands in it, copies files and forwards ports |
| `test/server/setup.yaml` | — | the setup answers for the install: a personal server with example names |
