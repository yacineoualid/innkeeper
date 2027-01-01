# Apps, workers and scheduled jobs

A project can run its own programs on its server, besides its sites: a Node.js or Python app, a queue worker, or a job on a schedule ([ADR-0025](../adr/0025-process-apps-workers-and-cron-jobs.md)). They are managed in the panel, in the project's **Apps and databases**, on the tab **Apps** ([what is where](#the-page)). What protects them is in the [threat note](../security/threat-note-processes.md).

## Who can do what

| Role | See processes and their environment | Create, change and remove them, and set variables |
|---|---|---|
| Owner | yes | yes |
| System administrator | yes | yes |
| Billing, Support, Auditor | yes, but not secrets' values | |

## The page

One list has all that runs in the project besides its websites: these programs, and the [apps in containers](container-apps.md). What has trouble comes first, with **Read why**. Each says in a line what it is, such as at which address a web app answers, or when a job runs. The button beside it does what people do with it most: **Restart**, **Start** or **Run it now**.

One of them opens at the side, or as a page of its own on a phone. There is all else: what it wrote, how it is built, its variables, its settings, and its end.

Beside the list stand:

- **Jobs**: how the last 20 runs of up to three jobs went, as a small chart and in a sentence;
- **What all of them know**: the variables that each app, worker and job here gets, with **Change them**;
- **Images that are not public**: [logins for registries](container-apps.md#registry-logins), if there are apps in containers.

**Add an app** has three ways: one from [our list](app-catalogue.md), your own app, a worker or a job, or one with a [Compose file](container-apps.md).

## Kinds

- **Web app**: it listens on the port in `$PORT`, on `127.0.0.1` (`$HOST`). Innkeeper gives each web app its own port, from 20000 to 29999, which stays the same while the app exists. Sites route their visitors to it.
- **Worker**: it runs in the background, with no port, such as Laravel's `php artisan queue:work`. It restarts if it stops.
- **Scheduled job**: it runs on a schedule, within a time limit, such as Laravel's `php artisan schedule:run` every minute.

Each runs as the project's user, in its sandbox: the same view of the server as the terminal and SFTP have, its own home and nothing else under `/home`. The project's CPU, memory and process limits cover all of its processes together.

A project can have **20** processes. A process's name is 2 to 32 lowercase letters, digits and hyphens, unique in the project; with its kind, it cannot be changed later.

## Settings

- **Command**: one line, such as `node server.js`, which the project's shell runs as a login shell, reading `~/.profile` as the terminal does: a command that works in the terminal works here the same way.
- **Folder**: where it runs, from the project's home, such as `apps/api`; empty for the home. It runs there also if your `~/.profile` goes to another folder.
- **Runtime**: Node.js (22, 24 or 26, from Node.js's own builds), Python 3.12, PHP (the versions PHP sites have), or none. The runtime puts its programs first in `PATH` (see [Runtimes](#runtimes)). With none, the command runs as it is: a program of your own in the home works too, or a Node.js from `nvm`.
- **Health-check path** (web apps): such as `/healthz`, asked every 30 seconds; empty to check only that the port takes connections.
- **Memory cap**: optional, at least 64 MiB, within the project's own limit.
- **Build command**: optional, such as `npm ci && npm run build`, run when you build from the panel (see [Builds](#builds)).

## Running

Each web app and worker runs as a service of the server's, started again when the server starts. A scheduled job runs on its schedule (see [Schedules](#schedules)). The state in the panel:

| State | What it means |
|---|---|
| **Runs** | It runs; a web app also passes its health check. |
| **Waits** | A job waits for its next run. How the last ones went is under **Its last runs**. |
| **Has trouble**, `Restarting` | It ended, and starts again after 5 seconds. The panel shows its last lines of output. |
| **Does not run**, `Stopped` | It ended 5 times within 5 minutes, so it is not started again at once. The server tries again 5 minutes later, in case the cause has passed, such as a database that was down; saving a change starts it at once. |
| **Has trouble**, `HealthCheckFailing` | Its health check failed 3 times in a row, so the server restarted it. |
| **Has trouble**, `PortTaken` | Another project's program held the web app's port; the server ended it and started the app (see [Ports](#ports)). |
| **Does not run**, `AccountNotReady` | The project's user is not on the server yet; it starts once it is. |
| **Does not run**, `RuntimeNotInstalled` | Its runtime could not be installed; the reason is shown, and the server tries again a minute later, then less often, and in the end every 10 minutes. |
| **Does not run**, `TimerFailed` | A scheduled job's schedule could not be set; the reason is shown. |
| **Stopped** | You stopped it: it does not run, on its schedule or with the server, until you start it again. |

- A web app's **health check** runs every 30 seconds from the server itself: its health-check path must answer with a status below 400 (redirects count), asked for the first domain of a site that the app serves, as many frameworks refuse other hosts (Django's `ALLOWED_HOSTS`); or, without a path, its port must take connections. An app that listens on another port than `$PORT`, or on another address than `127.0.0.1`, fails it.
- A change to a process's settings, or to an environment it gets, **restarts** it with the change. A scheduled job's next run has the change; a run that goes on is left to finish.
- To **stop**, a process gets `SIGTERM`, which reaches its own program, and 30 seconds to finish, then it is killed. A program that ends on `SIGTERM` without handling it stops cleanly too.
- Its **output**, standard output and errors, goes to the server's journal. **What it wrote** shows its latest 200 lines, with the times and the server's notes on its starts and stops, read from the server when you open it; **Fetch again** reads them anew. The panel also shows its last lines when it stops. The journal keeps them as long as its size on the server allows; on a server that keeps its journal in memory only, as AlmaLinux does unless told otherwise, a restart of the server clears them. What an earlier process of the same name wrote is not shown.
- **Stop** stops a process until you **Start** it again; it keeps its settings, its environment and its port, and a site that uses it answers 502 meanwhile. **Restart** restarts it at once, such as after you changed its code (or build it, see [Builds](#builds)); a process that systemd stopped trying to start starts again too. A scheduled job has **Run it now** in place of Restart; stopping it ends a run that goes on.

## Builds

A process with a **build command** can be built from the panel. Put the code in the project first, by SFTP, in the file manager, or with `git` in the terminal, which every server has, then use **Build and restart**, under **How it is built**.

- The build runs once, as the project's user in its sandbox, in the process's folder, with its runtime and its environment, secrets included. It does not get `PORT` and `HOST`, as the app may still run on them.
- If it **succeeds**, ending with exit status 0, the process restarts, also one that had failed too often to be started again. If it fails, the process is not restarted.
- The process keeps running during the build, while the build changes the files under it.
- A **stopped** process can be built too, and stays stopped: **Start** it afterwards. This suits a project whose memory does not hold the app and its build at once. A scheduled job's next run uses the build.
- **How it is built** shows how the last build went and the latest 500 lines of its output, with new lines as they come, also to those who may only look. The states are those of a job's [runs](#schedules). The output is kept as a process's logs are.
- A process has one build at a time, which ends after 30 minutes at the latest. **Stop build** ends it sooner, and the process is not restarted. Removing the process, or its build command, ends it too.
- The project's memory limit covers the build; the process's own memory cap does not.

With `NODE_ENV=production` in the environment, `npm ci` leaves out the development dependencies, which often hold the build's tools: use `npm ci --include=dev && npm run build`.

## Serving a web app

A web app answers visitors through a site, in one of two ways (ADR-0025, decision 4):

- **An App site** sends all of its domains' requests to one web app: choose *An app* as what the site runs, when you create the site or later under **What it runs**, and pick the web app. The site keeps everything sites have: its domains and `www.` aliases, its preview address, its certificates and the DNS check. It has no files.
- **A path route** sends one path of any site, static, PHP or App, to a web app, such as `/api` to a Node.js app behind a PHP site. `/api` takes `/api` and every path under `/api/`, not `/apix`; the longest path that matches wins, and the path reaches the app as it is, so the app answers `/api/users`, not `/users`. A path route comes before the site's own files: the site's page lists its path routes, so that none hides files by surprise. A site can have 20.

The services of [container apps](container-apps.md#domains-and-https) can serve sites and paths in the same way.

Only a web app of the same project can serve a site. A web app that a site uses cannot be removed: change or remove the site, or its path route, first.

The edge reaches the web app on its port, on `127.0.0.1`, and only if the project's own program accepted the connection: another program on the port gets no visitor, and the visitor gets **502** (see [Ports](#ports) and the [edge's guide](edge.md)). WebSockets pass through.

## Runtimes

The server installs a runtime the first time a process asks for it, which can take a minute; a runtime that cannot be installed shows the process **Failed** with `RuntimeNotInstalled` and the reason, and is tried again a minute later, then less often, and in the end every 10 minutes.

- **Node.js**: the newest release of the line, from [Node.js's own builds](https://nodejs.org/dist/). The server checks each download against the release's list of checksums, and that list's signature against the Node.js releasers' keys, which Innkeeper carries; a release that fails either is not installed. Once a day the server looks for a newer release of each line in use, installs it, and restarts that line's processes. It never goes back to an older release. `node`, `npm`, `npx` and `corepack` come first in `PATH`. The runtime is read-only: install packages in the project (`npm ci`), not globally.
- **Python 3.12**: the distribution's, with what virtual environments need. `python` and `python3` are 3.12, also on AlmaLinux, whose own `python3` is 3.9. Make a virtual environment in the project, such as `python3 -m venv .venv`, and use its programs: `.venv/bin/pip install -r requirements.txt`, then a command such as `.venv/bin/gunicorn app:app`.
- **PHP**: the command-line program of the version, with the extensions PHP sites have, as `php`. Laravel's queue worker is `php artisan queue:work`.

The runtimes are also in the terminal, under `/opt/innkeeper/runtimes`, though not in its `PATH`.

## Ports

A web app's port is its project's alone:

- On any of the server's own addresses, only the project's own programs, the edge and the server's administrators can connect to it. Ports 20000 to 29999 are closed to the outside, even for an app that listens on every address.
- Another project's program that takes the app's port, such as while the app restarts, gets none of its visitors (see [Serving a web app](#serving-a-web-app)), but the app cannot start again. The server looks every 30 seconds: it pauses the other project for a moment, ends its program that holds the port, and starts the app, which shows `PortTaken` until its next check passes.

**On a server without customers, every other port is open to every project.** Only the ports that Innkeeper gives web apps are guarded there. A program of yours that listens on another port, even on `127.0.0.1` only, answers any other project's programs. Once one project on the server is a customer's, [no project reaches another's](customers.md#what-projects-reach-of-each-other). It is still good to be careful:

- Never run a web app with a debugger's port open, such as `node --inspect` (9229): whoever connects runs code in your project.
- Give a helper of your own, such as a Redis or a search engine, a Unix socket in the project's home, or a password.
- Leave ports 20000 to 29999 to Innkeeper: a program of yours on a port that another project's app gets is ended.

## Schedules

A scheduled job's schedule is cron's five fields: minute, hour, day of the month, month and day of the week, such as `*/15 * * * *` (every 15 minutes) or `30 2 * * 1-5` (at 02:30 on weekdays). `@hourly`, `@daily`, `@weekly`, `@monthly` and `@yearly` work too; `@reboot` does not: use a worker.

- The panel shows the next runs as you type, in your own time.
- The schedule is in a **time zone**: UTC unless you choose one, such as `Europe/Paris`.
- As in cron, when both the day of the month and the day of the week are set, the job runs on **either**: `0 0 13 * 5` runs on the 13th and on Fridays.
- A run due while the last one still runs is skipped: the job runs next at the next time of its schedule. Runs missed while the server was off are not made up.
- A run is ended at its **time limit**: an hour unless you choose another, from 1 minute to a day. It gets `SIGTERM`, and 30 seconds to finish.
- **Run it now** starts a run at once, besides the schedule, unless one goes on.

**Its last runs** shows a job's last 20 runs, on its schedule and by hand, newest first: when each started, how it ended, how long it took, and its **Output**.

| Run | What it means |
|---|---|
| **Running** | It goes on. |
| **Succeeded** | Its command ended with exit status 0. |
| **Failed** | Its command ended with another exit status, which is shown. The job runs again at the next time of its schedule, not before. |
| **Timed out** | It was ended at its time limit. |
| **Out of memory** | It was ended at its memory cap, or the project's limit. |
| **Stopped** | It was ended before it finished: the job was stopped, or the server. |

## Environment

The project has an environment that all its processes get, and each process can add its own; a process's own variable wins over the project's of the same name.

- A name has letters, digits and underscores, and does not start with a digit. `PORT`, `HOST`, `PATH`, `HOME`, `USER`, `LOGNAME`, `SHELL`, `PWD`, `TERM`, `LANG` and names starting with `INNKEEPER_` are Innkeeper's.
- A value is text of up to 32 KiB. An environment has at most 100 variables.
- Setting a name that is there replaces its value. A change restarts the processes that get it.
- Put passwords and keys in the environment, not in a **command**, which the panel shows to everyone who may see the project.
- **Secrets**: tick *Secret* for passwords and keys. A secret is sealed with the control plane's key-encryption key at once, never shown again, and opened only on its way to the server. The server keeps it in a file only root reads, and the process gets it in its environment.

Apps that read a `.env` file of their own, such as Laravel, can keep doing so: edit it in the file manager.

## For administrators

- Each process is a systemd service, `innkeeper-proc-<project>-<name>.service`, in the project's slice: `systemctl status` and `journalctl -u` work on it as root.
- A scheduled job also has a timer, `innkeeper-proc-<project>-<name>.timer`: `systemctl list-timers 'innkeeper-*'` shows when each runs next. The timer starts `innkeeper-job@<project>-<name>.service`, which starts the job's service if it does not run. The timer does not start it directly, as systemd would then hold a run that is due during another and start it right after, and a job slower than its schedule would never pause.
- A process with a build command also has `innkeeper-build-<project>-<name>.service`, which runs the build once; `journalctl -u` shows its output. When the build succeeds, that service restarts the process, whether or not the agent runs.
- Runtimes are in `/opt/innkeeper/runtimes`: `node-<line>` is a link to the release in use, `python-3.12` and `php-<version>` are folders of links to the distribution's programs. The keys that sign Node.js's releases are in the agent; when Node.js's releasers change, a new version of Innkeeper brings theirs.
- What a process runs, its command, folder and environment with its secrets, is in `/etc/innkeeper/processes/<project>/<name>.json`, which only root reads, and what its build runs in `<name>.build.json` beside it. systemd opens it as root and gives it to the process's sandbox on its standard input, so none of it is in the unit file or on a command line.
- When another project's program holds an app's port, the agent's log says which (`journalctl -u innkeeperd`), and its slice, `user-<uid>.slice`, is paused through its `cgroup.freeze` for 30 seconds at most. `innkeeper-thaw-<uid>.timer` lets it go on after 2 minutes should the agent stop meanwhile. An app that stays **Failed** with *address already in use*, although `ss -ltn` shows nothing on its port, has its port held by a program that hides it: remove the app and add it again, and it gets another port.
- The rule on the ports is the nftables table `inet innkeeper-apps`, which `innkeeper-apps-firewall.service` loads; the agent loads it again if it goes, such as when nftables's own service is restarted.

## Audit

Creating, changing, removing, starting, stopping and restarting processes, running a scheduled job by hand, and starting and stopping a build, is recorded in the audit log (`hosting.process_created`, `hosting.process_updated`, `hosting.process_removed`, `hosting.process_started`, `hosting.process_stopped`, `hosting.process_restarted`, `hosting.process_run`, `hosting.process_build`, `hosting.process_build_stopped`), as is setting and removing variables (`hosting.environment_variable_set`, `hosting.environment_variable_removed`), with the variable's name and whether it is a secret, never its value.
