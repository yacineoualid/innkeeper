# Apps, workers and scheduled jobs

A project can run its own programs on its server, besides its sites: a Node.js or Python app, a queue worker, or a job on a schedule ([ADR-0025](../adr/0025-process-apps-workers-and-cron-jobs.md)). They are managed in the panel, on the project's page, under **Apps, workers and scheduled jobs**.

> **In this version, servers do not run them yet.** You can set them up, with their environment, and each shows **Degraded** with `ProcessesNotRunYet`. The next version of the agent runs them, and sites route to web apps.

## Who can do what

| Role | See processes and their environment | Create, change and remove them, and set variables |
|---|---|---|
| Owner | yes | yes |
| System administrator | yes | yes |
| Billing, Support, Auditor | yes, but not secrets' values | |

## Kinds

- **Web app**: it listens on the port in `$PORT`, on `127.0.0.1` (`$HOST`). Innkeeper gives each web app its own port, from 20000 to 29999, which stays the same while the app exists. Sites route their visitors to it.
- **Worker**: it runs in the background, with no port, such as Laravel's `php artisan queue:work`. It restarts if it stops.
- **Scheduled job**: it runs on a schedule, within a time limit, such as Laravel's `php artisan schedule:run` every minute.

Each runs as the project's user, in its sandbox: the same view of the server as the terminal and SFTP have, its own home and nothing else under `/home`. The project's CPU, memory and process limits cover all of its processes together.

A project can have **20** processes. A process's name is 2 to 32 lowercase letters, digits and hyphens, unique in the project; with its kind, it cannot be changed later.

## Settings

- **Command**: one line, which bash runs, such as `node server.js`. A command that works in the terminal works here the same way.
- **Folder**: where it runs, from the project's home, such as `apps/api`; empty for the home.
- **Runtime**: Node.js (22, 24 or 26, from Node.js's own builds), Python 3.12, PHP (the versions PHP sites have), or none. The runtime puts its programs first in `PATH`. With none, the command runs as it is: a program of your own in the home works too, or a Node.js from `nvm`.
- **Health-check path** (web apps): such as `/healthz`, asked every 30 seconds; empty to check only that the port takes connections.
- **Memory cap**: optional, at least 64 MiB, within the project's own limit.
- **Build command**: optional, such as `npm ci && npm run build`, run when you build from the panel.

## Schedules

A scheduled job's schedule is cron's five fields: minute, hour, day of the month, month and day of the week, such as `*/15 * * * *` (every 15 minutes) or `30 2 * * 1-5` (at 02:30 on weekdays). `@hourly`, `@daily`, `@weekly`, `@monthly` and `@yearly` work too; `@reboot` does not: use a worker.

- The panel shows the next runs as you type, in your own time.
- The schedule is in a **time zone**: UTC unless you choose one, such as `Europe/Paris`.
- As in cron, when both the day of the month and the day of the week are set, the job runs on **either**: `0 0 13 * 5` runs on the 13th and on Fridays.
- A run due while the last one still runs is skipped. Runs missed while the server was off are not made up.
- A run is ended at its **time limit**: an hour unless you choose another, from 1 minute to a day.

## Environment

The project has an environment that all its processes get, and each process can add its own; a process's own variable wins over the project's of the same name.

- A name has letters, digits and underscores, and does not start with a digit. `PORT`, `HOST`, `PATH`, `HOME`, `USER`, `LOGNAME`, `SHELL`, `PWD`, `TERM`, `LANG` and names starting with `INNKEEPER_` are Innkeeper's.
- A value is text of up to 32 KiB. An environment has at most 100 variables.
- Setting a name that is there replaces its value. A change restarts the processes that get it.
- **Secrets**: tick *Secret* for passwords and keys. A secret is sealed with the control plane's key-encryption key at once, never shown again, and opened only on its way to the server. The server keeps it in a file only root reads, and the process gets it in its environment.

Apps that read a `.env` file of their own, such as Laravel, can keep doing so: edit it in the file manager.

## Audit

Creating, changing and removing processes is recorded in the audit log (`hosting.process_created`, `hosting.process_updated`, `hosting.process_removed`), as is setting and removing variables (`hosting.environment_variable_set`, `hosting.environment_variable_removed`), with the variable's name and whether it is a secret, never its value.
