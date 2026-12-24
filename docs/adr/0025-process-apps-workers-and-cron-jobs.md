# 0025. Process apps, workers and cron jobs

- **Status**: Accepted (2026-12-24)
- **Date**: 2026-12-20

## Context

Slice 6 of the [P1 plan](../p1-plan.md) runs a project's own programs, besides its static and PHP sites:

- Node.js and Python apps as systemd services in the account's slice and sandbox, with a start command, environment and secrets, a health check, a restart policy and logs; the edge routes a domain or a path to them, WebSockets included;
- workers, with no HTTP port;
- cron jobs as systemd timers, with their output and history;
- server checks: a Node.js app and a cron job.

P1's exit needs it twice: "a Laravel app" (a PHP site, plus its queue worker and its scheduler, `php artisan schedule:run` each minute) and "a Node.js app".

What exists:

- **Accounts** are Linux users from UID 100000 (ADR-0005), each with a systemd slice, `user-<uid>.slice`, that carries its CPU, memory and process limits. There are no disk quotas yet. Their systemd user managers are masked (ADR-0024), so a project cannot run services of its own.
- **Two sandboxes for an account's code**:
  - shells, SFTP and the panel's terminal run in `ik-cage`, a bubblewrap sandbox: the home alone, a written `/etc/passwd` and part of `/etc`, private `/tmp` and `/proc`, no FIFOs (ADR-0005, ADR-0024);
  - PHP-FPM runs as a systemd service in the account's slice, with systemd's own sandbox options (`ProtectHome=tmpfs` and the home bound back, `ProtectSystem=strict`, no new privileges, no `mknod`; ADR-0021). It sees the server's real `/etc/passwd`.
- **The edge** keeps a routing table of hosts, each with one action: files of a document root, a redirect, or a backend address (ADR-0020). PHP sites use the backend `127.0.0.1:8008`, Apache, which an nftables rule lets only root and the edge reach (`meta skuid`, ADR-0021).
- **Agent requests** read a server's logs for the panel (ADR-0022); **sealed secrets** use the control plane's key-encryption key, as setup's secrets do (ADR-0014).
- **Runtimes on the servers**: Ubuntu 24.04 ships Node.js 18.19 (out of support since April 2025) and Python 3.12; AlmaLinux 9 offers Node.js 18 to 22 as module streams, and Python 3.9, with 3.11 and 3.12 alongside. Node.js's supported LTS lines are 22, 24 and 26. PHP's CLI comes with slice 3's versions.
- **systemd** is 255 on Ubuntu 24.04 and 252 on AlmaLinux 9: both know `SocketBindAllow=`/`SocketBindDeny=` (from 249), but neither is built with the BPF framework they need (second lab, below); only 255 has `RestartSteps=` (from 254).

## Decision

1. **A project runs processes of three kinds**: web apps, workers and scheduled jobs.
   - Each has a name (`[a-z][a-z0-9-]{1,31}`, unique in its project), a command line that bash runs, a working folder in the home, a runtime (decision 5), its own environment besides the project's (decision 6), and an optional memory cap below the account's. A project may have 20.
   - A **web app** also gets a port from Innkeeper (decision 3) and an optional health-check path (decision 7). It is served through a site (decision 4).
   - A **scheduled job** has a schedule (decision 8), a time zone (UTC by default) and a time limit (one hour by default, a day at most).
   - A worker is a web app without a port. Laravel's queue worker is one, with `php artisan queue:work`; its scheduler is a scheduled job.
2. **Each process is a systemd service of the agent's, run as the account in its cage** (Q4).
   - `innkeeper-proc-<account>-<name>.service`: `User=` and `Group=` the account, `Slice=user-<uid>.slice`, so the account's limits cover it, `MemoryMax=` if set, and `ExecStart=` running `ik-cage` with bash and the command. The process sees what the terminal sees, so a command that works in the terminal works as a process.
   - Around the cage, the same hardening as PHP-FPM's units where bubblewrap allows it; on AlmaLinux, `unconfined_service_t`, as for the other account units.
   - What the process runs, its command, folder and environment, comes from a file only root reads, `/etc/innkeeper/processes/<account>/<name>.json`, which systemd opens before it drops privileges and gives `ik-cage` on its standard input. So the unit holds nothing people wrote, and nothing of it is on a command line (amended, see below).
   - Web apps and workers restart when they exit (`Restart=always`), after 5 seconds; after 5 starts within 5 minutes, systemd stops trying, and the process shows **Failed** with its last lines of output. The agent starts it again 5 minutes later, as the cause may have passed, such as a database that was down.
   - A scheduled job is a service started by a timer of the same name, through a small unit of its own (corrected on 2026-12-22, see decision 8); `RuntimeMaxSec=` ends a run at its time limit.
   - Removing a process stops and removes its units and its file.
3. **The edge reaches a web app on a loopback port that Innkeeper gives it** (Q1).
   - The control plane gives each web app a port from 20000 to 29999, unique on its server, and the process gets `PORT` and `HOST=127.0.0.1`.
   - **Connecting:** an nftables rule lets only root, the edge and the port's own account connect to it, on any of the server's own addresses, and drops the range from outside (lab).
   - **Binding** (amended, see below): every 30 seconds, the agent reads who listens on each web app's port, ends another account's process it finds there, and restarts the app, which shows `PortTaken` until its next check passes. systemd's `SocketBindDeny=` would stop such a bind, but it does nothing on either supported system.
     - *Corrected on 2026-12-22, by the attacks of the fourth pull request.* The agent looked only at apps that were active, and an app without its port ends at once, so it never came back. A holder could also take the port again as soon as it was free, or bind it without listening, which no table of the kernel shows. The agent now looks whatever the app's state, finds holders by the sockets that the accounts' processes have open, and pauses everything the holder's account runs (its cgroup's freezer) until the app listens, for 30 seconds at most.
   - **And the edge checks the listener:** the edge reads which user owns the other end of each connection it opens to an app (`/proc/net/tcp`, which it may read as itself), and answers 502 if it is not the app's account. Checking after connecting, rather than before, leaves no moment in which another process could take the port (amended). It asks the kernel's socket diagnostics for that one connection. Before Linux 6.17, a connection that the app has not accepted yet is root's, so for one that waits the edge asks for its listener's user (corrected on 2026-12-22). The lab showed that the nftables rule alone lets the edge reach another account's process on a free port.
4. **Sites route to web apps** (Q6).
   - A new site kind, **App**, sends its domains to one of the project's web apps; it keeps everything sites have: `www.` aliases, previews, certificates, DNS checks.
   - Any site may also send **path prefixes** to the project's web apps, such as `/api` to a Node.js app behind a PHP site. The prefix is kept in the request, and the longest prefix wins.
   - WebSockets pass through, as Caddy's reverse proxy does. The edge's routing table (ADR-0020) gains, per host, its path routes and, per backend, the account that must own its port.
5. **Runtimes** (Q2).
   - **Node.js**: the official builds of its supported LTS lines (22, 24 and 26 today). The agent takes the newest release of each line it needs and checks its `SHASUMS256.txt` with `gpgv` against the Node.js release keys pinned in the agent. It installs it in `/opt/innkeeper/runtimes/node-<line>`, root's and read-only, which the cage shows. It looks for new releases daily, switches the folder whole, and restarts the processes on that line.
   - **Python**: the distribution's 3.12, installed by the agent when a process asks for it; virtual environments live in the home.
   - **PHP**: the CLI of the versions slice 3 installs.
   - **None**: the command runs as it is, so anything in the home works too, such as a Go program or a Node.js from `nvm`.
   - The runtime sets the process's `PATH`.
6. **Environment and secrets** (Q3).
   - A project has an environment that all its processes get, and each process adds its own; a process's own value wins.
   - A value is a **setting**, shown in the panel, or a **secret**: write-only in the panel once saved, sealed with the key-encryption key in the control plane's database, and in the stored desired state. The control plane unseals secrets only as it sends the desired state to the server, which keeps them in the root-only file of decision 2.
   - The audit log records which names changed, never values. A change restarts the processes that use it.
7. **Health, restarts and logs.**
   - A web app with a health path is asked for it every 30 seconds, over loopback, with its first domain as the host; without one, the agent checks that its port takes connections. Three failures in a row show **Degraded** with the reason, and restart it.
   - Output goes to journald. The panel shows a process's latest lines through an agent request, as for sites' logs (ADR-0022), with a button to fetch them again.
   - Starting, stopping and restarting a process are in the panel, and audited.
8. **Scheduled jobs** (Q5).
   - The schedule is cron's five fields, which the control plane turns into the timer's `OnCalendar=` lines and checks. When both the day of the month and the day of the week are set, cron means *either*, so the timer gets one line for each (lab). The panel shows the next five runs.
   - A run that would start while the last one still runs is skipped. Runs missed while the server was off are not made up.
   - *Corrected on 2026-12-22.* This said "as a timer does", but a timer does not: systemd holds the run that is due and starts it as soon as the last one ends, so a job slower than its schedule would never pause (lab). `DeferReactivation=`, which changes that, came with systemd 257; Ubuntu 24.04 has 255 and AlmaLinux 9 has 252. So the timer starts `innkeeper-job@<account>-<name>.service`, which runs `systemctl start --no-block` on the job's service: that does nothing while the job runs.
   - **Run now** starts one at once.
   - The panel shows the last 20 runs: when, how long, the exit status, and each run's output, from the journal by systemd's invocation ID.
9. **Builds.** A process may have a build command, such as `npm ci && npm run build`. **Build and restart** in the panel runs it as a one-off service in the same cage, shows its output, and restarts the process if it succeeds. Code reaches the home by SFTP, the file manager or `git` in the terminal; deploys from Git come later.
   - *Details settled on 2026-12-22, while building it.* The build is `innkeeper-build-<account>-<name>.service`, a oneshot with the process's folder, runtime and environment, but not `PORT` and `HOST`, on which the app may still run. It ends after 30 minutes at the latest, or with **Stop build**. The project's limits cover it; the process's own memory cap does not, as builds often need more than what they build.
   - systemd restarts the process (`ExecStartPost=+`), not the agent, so an agent that restarts during a build changes nothing. A stopped process may be built and stays stopped, which suits a project whose memory does not hold the app and its build at once; a scheduled job's next run uses the build.
   - The panel shows the last build only, from the journal as for runs.
10. **Audit**: creating, changing and removing processes, environment names, builds, runs started by hand, and starts, stops and restarts.
11. **Server checks**, on both systems:
    - a Node.js web app with a WebSocket echo, served through the edge over HTTPS on its own domain and on a path of the static site; restarted after it crashes; **Degraded** when its health path fails;
    - another account can neither connect to its port, nor bind it while the app is down, nor receive the edge's requests from it;
    - a worker, and a scheduled job each minute, with its runs and output in the panel, **Run now**, and a run that overruns its limit ended;
    - a Python app, and a PHP worker;
    - the processes' secrets are not readable by another account.
12. **Pull requests:**
    1. processes, the project's environment and sealed secrets in the contract, the store, the panel and the desired state; schedules turned into timer lines;
    2. the agent's units, runtimes, ports and their guards, and the edge's App sites, path routes and listener check;
    3. scheduled jobs' timers and history, logs in the panel, builds;
    4. a threat note (the ports, the secrets, the cage around long-running code), the guide, and the attacks in the server checks.

## Questions for the owner

The owner took all six recommendations on 2026-12-20, and accepted the amendment below the same day.

| | Question | Recommended and decided |
|---|---|---|
| Q1 | **How the edge reaches a web app.** (a) A loopback port from Innkeeper's range, guarded three ways: nftables for who connects, `SocketBindDeny=` for who binds, and the edge checking who listens (decision 3). (b) A Unix socket per app, in a folder only its account may write, which the edge's group may reach. (c) Both: a socket when the app can listen on one. | **(a)**. Every framework listens on `PORT`; few listen on a socket (`next start` cannot), and (c) would make two paths to test and explain. A socket's permissions would make the guards needless, but each guard of (a) is small, and the lab showed two of them working. |
| Q2 | **Where runtimes come from.** (a) Node.js's official builds, checked against its release keys, newest release of each LTS line, with the distribution's Python and slice 3's PHP (decision 5). (b) The distributions' packages only. (c) None from Innkeeper: people bring their own (`nvm`, `pyenv`) and give the full command. | **(a)**, with (c) always possible. Ubuntu 24.04's Node.js is out of support, and AlmaLinux's choices differ; one version per server would not let two apps use two lines. Pinning keys rather than sums lets the agent take security releases without an Innkeeper release, unlike phpMyAdmin's pinned sums (ADR-0023). Python's distribution packages are current enough on both systems. |
| Q3 | **Environment and secrets.** (a) A project environment and each process's own, with secrets sealed and write-only (decision 6). (b) Each process's own only, all values shown, stored as other settings are. (c) Nothing in Innkeeper: apps read a `.env` file that people edit in the file manager. | **(a)**. A web app and its worker usually share a database URL and keys; secrets in the control plane's database and its backups stay sealed. (c) still works for apps that read their own `.env`, as Laravel does. |
| Q4 | **The sandbox around a process.** (a) `ik-cage`, inside the systemd service (decision 2): the same view as shells and the terminal. (b) systemd's own sandbox options only, as PHP-FPM has. | **(a)**. What people try in the terminal then runs the same way as a process, and long-running code sees a written `/etc/passwd`, not the server's list of every account. It costs a bubblewrap per process, and puts the cage's AppArmor profile and SELinux context on the path of every process, which the server checks cover. |
| Q5 | **How schedules are written.** (a) cron's five fields, turned into timer lines, with the next runs shown (decision 8). (b) systemd's calendar syntax as it is. | **(a)**. It is what people know and what cPanel and most hosts take; the lab turned the usual forms into timer lines, cron's day rule included. (b) is more expressive, but few people write it. |
| Q6 | **Path routes.** (a) In this slice: any site may send path prefixes to its project's web apps (decision 4). (b) Domains only for now; paths later. | **(a)**. The plan's slice says "a domain or a path", and a Node.js API behind a PHP or static site is common. It adds path routes to the edge's table, and a check that a prefix does not hide the site's own files by surprise: the panel lists them under the site. |

## Lab (2026-12-20)

In Claude's container (Ubuntu 24.04, nftables 1.0.9, Node.js 22, systemd-analyze 255, no systemd running). Two accounts, 100000 and 100001, and an `innkeeper-edge` user.

| What was tried | Result |
|---|---|
| A Node.js app as account 100000, `listen(PORT)` with no host | It listened on every address, `0.0.0.0:21000`: apps must be guarded whatever they listen on, which is why the rule also drops the range from outside |
| An nftables set of (port, account) pairs, and an output rule refusing connections to 20000–29999 on any local address (`fib daddr type local`) unless from root, the edge or the pair's account | Root, the edge and the owner reached the app on `127.0.0.1` and on the server's own address; account 100001 was refused on both |
| The app stopped, and account 100001 listening on the free port | The edge reached the squatter: the connect rule alone does not stop it |
| The edge, as itself, reading `/proc/net/tcp` for the port's listener | It read the owner's UID: 100000 for the app, then 100001 for the squatter. So the edge can refuse a listener that is not the app's account |
| Cron's `*/15 * * * *`, `30 2 * * 1-5`, `0 0 1 * *`, `0 3 * * 0`, `5 4 * * *` as timer lines, through `systemd-analyze calendar` | Each gave cron's next runs |
| Cron's `0 0 13 * 5` (the 13th or a Friday) | One timer line would mean Friday the 13th; two lines, `*-*-13` and `Fri *-*-*`, gave cron's runs |

Not tried here, for the server checks: bubblewrap inside a hardened system service under Ubuntu's AppArmor and AlmaLinux's SELinux; `gpgv` on Node.js's signed sums on both systems.

A second lab, building the agent's part (slice 6's second pull request), in the same container:

| What was tried | Result |
|---|---|
| The feature list of Ubuntu 24.04's systemd 255 (`systemctl --version`), and of AlmaLinux 9's 252, read from its package (`systemd-252-79.el9_9.1`) | Both are built `-BPF_FRAMEWORK`. `SocketBindAllow=` and `SocketBindDeny=` need it, so on both systems they would be ignored: decision 3's guard on binding cannot come from systemd |
| The cage under mounts like systemd's hardening, one at a time | `/proc/sys` read-only (`ProtectKernelTunables=`) or `/proc/kmsg` covered (`ProtectKernelLogs=`): bubblewrap cannot mount the cage's `/proc` ("Operation not permitted"), as the kernel refuses a new `/proc` where parts of the old one are covered. A `/proc` with `hidepid=invisible` (`ProtectProc=`), a read-only `/sys/fs/cgroup` (`ProtectControlGroups=`), read-only `/usr` and `/etc` with a covered `/usr/lib/modules`, a tmpfs `/home` with the home bound back, and no new privileges: the cage works |
| **Later (2026-12-22):** systemd 255 itself, run as PID 1 in namespaces of its own, with the units the agent writes | `ProtectHostname=` stops the cage too: with a mount namespace, systemd covers `/proc/sys/kernel/hostname` and `domainname`. No process would have started with it; the units leave it out, and the cage has a host name of its own. Without it, a caged app in the account's slice got its secret, answered its health check, logged to the journal, restarted, ended as Failed after a crash loop, and stopped cleanly. The edge, in its own unit and sandbox, served it over HTTPS as an App site and on a path route, WebSocket included, and answered 502 where another account listened |
| A job of 7 seconds on a timer of every 5, for 30 seconds, under the same systemd 255 | Started by the timer itself: each run began as the last one ended, every 7 seconds. Started through a unit that runs `systemctl start --no-block`: a run every 10 seconds, on the schedule, the ones between skipped. A timer stopped and started again waited for its next time |
| Runs read from systemd's own messages in the journal (`_PID=1`), by invocation ID | Each run's start, end, exit status, time limit and stop came out right. An account that wrote the same fields to the journal itself was not taken for systemd |
| **Later (2026-12-22):** account 100001 takes the port of a crashed app: once; with twelve processes that each try a thousand times a second; and bound without listening | Before the correction, the app stayed down in all three. After it, the app had its port back at the agent's next check, and the account's other processes went on. A process whose cgroup is frozen can still be killed |
| A credential (`LoadCredential=`) for the environment | Not used: systemd caps a credential at 1 MiB, and two environments of 100 values of 32 KiB are larger. `StandardInput=file:` has no such cap |
| bubblewrap reading its options from a file descriptor (`--args`) | Options and `--setenv` values, multi-line ones included, come through; the command must stay on the command line. A secret then appears in no `/proc/<pid>/cmdline` |
| Stopping a caged app with a `SIGTERM` handler, the signal sent to every process of the tree, as systemd's default does | The app was killed before its handler ran: bubblewrap's outer process died of the signal, and `--die-with-parent` ended the cage. Sent to `ik-cage` alone, which passes it to the command's process group in the cage, the handler ran and `ik-cage` returned the app's status (0, or 143 for an app without a handler) |
| The connect rule loaded as the agent writes it, an app as account 100000 in the cage, then a squatter as account 100001 on the freed port | Root, the edge and the owner reached the app on `127.0.0.1` and the server's address; 100001 was refused. The agent read the squatter's UID from `/proc/net/tcp`, found its process by the socket's inode, killed it, and the port was free |

## Consequences

- **The agent manages more units**: a service per process, a timer per job, a one-off service per build, and an nftables set; it checks who listens on the apps' ports, and ends another account's process there. A process is gone when its project is.
- **The edge does more than route**: it checks the listener of each connection it opens to an app, and matches path prefixes. Both are in its hot path; the check costs a read of the kernel's socket table per new connection, not per request, as connections are reused.
- **Secrets travel differently** from other settings: sealed in the stored desired state, unsealed on the way to the server. ADR-0013's desired state gains that step.
- **Node.js updates restart processes**, briefly, without a release of Innkeeper; the Node.js release keys pinned in the agent change with Node.js's release team, and need an Innkeeper release then.
- **journald holds processes' output**: its size limit is the server's, and people read it in the panel, not over SSH, as their user manager is masked.
- **AlmaLinux's systemd 252** has no `RestartSteps=`, so restarts use a fixed delay on both systems.
- **Known gaps for the threat note:**
  - all of an account's processes share its limits and its sandbox; one process can read another's files, as the same user;
  - outgoing network is open, as for PHP; ADR-0005's network limits are still to come;
  - secrets are plain in each process's environment, which the account's own processes can read;
  - another account can hold an app's free port, such as while the app restarts, for up to the agent's 30 seconds between checks; the edge does not forward to it, so it can keep the app from starting again only that long. One that hides a socket that does not listen, such as in a message between two of its processes, is not found.
  - only web apps' ports are guarded: a program that listens on any other port of the server answers every project on it, such as a debugger. ADR-0005's network rules (point 5) would close that.
  - the journal is one for the whole server, and a project that writes enough pushes the others' output, and the server's, out of it earlier.

## Amendment (2026-12-20, accepted by the owner)

The second lab, above, changed three things while the agent's part was built:

1. **The guard on binding.** `SocketBindDeny=` does nothing on Ubuntu 24.04 or AlmaLinux 9: their systemd has no BPF framework. Instead the agent ends another account's process that listens on a web app's port, within 30 seconds, and restarts the app; and the edge checks the listener after connecting, which has no race. Recommended. The other way is a small BPF program of the agent's own, attached to the accounts' cgroups, which would refuse the bind itself; it needs testing on both kernels and its own loader, so it is left for after the external audit.
2. **The file the process's settings come from** holds the command and folder as well as the environment, as JSON, and reaches `ik-cage` on its standard input. A line break in a command could otherwise start a directive in the unit file, and `ik-cage` passes everything to bubblewrap through a file, as a command line can be read by other users.
3. **Failed processes are tried again** 5 minutes after systemd stops trying.

## Alternatives considered

- **A user per app**, with Innkeeper's own UIDs inside a project: finer isolation, but the account is the unit of isolation, limits and files everywhere else.
- **Systemd user managers**, with each project managing its own units: masked for SSH's sake (ADR-0024), and they would run outside the cage.
- **A process manager inside the account** (PM2, supervisord): one more daemon per account, out of the slice's view and with its own restarts and logs.
- **Phusion Passenger**, as cPanel uses: ties apps to Apache or NGINX, and runs them under its own spawner.
- **A network namespace per app** (`PrivateNetwork=` with `systemd-socket-proxyd`): no port games at all, but the app would lose its outgoing network and its loopback databases.
- **Socket activation** for web apps: few frameworks take a socket from systemd.
- **Containers** for apps: slice 7, for those who want them.
