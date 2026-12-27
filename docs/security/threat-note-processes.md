# Threat note: web apps, workers and scheduled jobs

This note covers the programs that a project runs on its server besides its static and PHP sites, as P1's slice 6 ships them ([ADR-0025](../adr/0025-process-apps-workers-and-cron-jobs.md), [guide](../admin/processes.md)): web apps on a port of the server's loopback, workers, scheduled jobs and builds; the environment and secrets they get; the runtimes the server installs for them; and how the edge reaches the apps. It builds on the isolation of accounts ([threat note](threat-note-isolation.md)), on the edge ([threat note](threat-note-edge.md)), and on the agent's desired state and requests ([ADR-0022](../adr/0022-agent-requests.md), [nodes threat note](threat-note-nodes.md)). It is listed for the external security audit.

## Assets

- **Each project's secrets**: database URLs, API keys and signing keys in its environment.
- **Each project's code and data**, which its processes read and change.
- **Each web app's port**: whoever listens on it would answer the project's visitors, and whoever connects to it goes around the edge.
- **The server**: root, which writes the services and installs the runtimes, and the other projects.
- **Availability**: long-running programs share the server's CPU, memory, ports and journal.

## Threats and mitigations

### The ports

Every user of a server may bind any free port above 1023, and connect to any port on loopback. A web app's port is therefore guarded three times: who may connect, who may answer the edge, and who may keep it.

| Threat | Mitigation | Test |
|---|---|---|
| Another project connects to an app directly, going around the edge, or from outside to an app that listens on every address | The nftables table `inet innkeeper-apps` lets only root, the edge and the port's own account connect to ports 20000 to 29999, on any of the server's own addresses, IPv4 and IPv6, and drops the range from outside. The apps' services require the rule. The agent loads it again within 30 seconds if it goes | `TestAppsFirewallRules`; `process.sh process-attacks` (an app on every address: refused on each to the second project, with root and the project itself let in) |
| Another project's program takes an app's port while the app is down, and gets its visitors' requests, cookies and passwords | The edge asks the kernel which user accepted each connection it opens, and answers 502 unless it is the app's account. The connection exists already, so nothing can change in between. One that the app has not accepted yet is its listener's | `TestConnOwner`, `TestConnOwnerUnaccepted`, `TestTransportCheck`, `TestEdgeApps`; `process.sh process-attacks` (a squatter on the port of a crashed app: the edge never answers with its page) |
| Another project keeps an app's port, so that the app cannot start again: a program that binds the port, one of many that takes it as soon as it is free, or one that binds it without listening, which no table of the kernel shows | Every 30 seconds, for every app that does not listen on its port, whatever state it is in, the agent looks for the accounts' processes that hold the port by the sockets they have open. It pauses everything the holder's account runs, ends the processes that hold the port, starts the app, and lets the account go on once the app listens, or after 30 seconds. systemd lets the account go on after 2 minutes should the agent stop in between | `TestTakePorts`, `TestBoundPorts`, `TestProcPorts`; `process.sh process-attacks` (twelve processes that each try a thousand times a second: the app has its port back at the agent's next check, and the other project goes on). The one that does not listen was tried in Claude's lab |
| An account is made to lose processes or be paused by someone else | Only a process with a socket bound to another project's app port is ended, and only its account paused. The server's own users are left alone and reported. A PID is checked again through a pidfd before it is ended | `TestTakePorts`, `TestProcPorts` |
| The health check, made by root, is turned against the server | It connects to the app's port on `127.0.0.1` only, with a path that starts with `/`, follows no redirect, uses no proxy, waits 5 seconds and reads at most 64 KiB | `TestProbeApp`, `TestCheckHealthPath` |

### What runs, and as whom

| Threat | Mitigation | Test |
|---|---|---|
| A command, a folder, a variable or a build command from the panel becomes a systemd directive, or an argument of a program that root runs | The units hold only names that Innkeeper checks. What people write goes into a JSON file that only root writes, which systemd opens and `ik-cage` reads on its standard input; bash runs the command as the account, in its cage. The control plane and the agent both check it | `TestCheckCommand`, `TestProcessesApply`, `TestProcessesApplyRefusals`, `TestBuildApply` |
| A process reads other projects' files, other processes, or the server's secrets, or gains rights | It runs as the project's user in its cage: its own home only, its own `/proc` and `/tmp`, a written `/etc/passwd`, no FIFOs, no new privileges. systemd's sandbox stands around the cage, and on Ubuntu the cage's AppArmor profile | `process.sh process` (what the app itself sees); the threat note on isolation |
| A project's process takes the server's CPU, memory or processes | Each is in the project's slice, with the project's limits, however many processes it has (20 at most); an optional memory cap for each. A crash loop stops after 5 starts in 5 minutes, a scheduled run at its time limit, a build after 30 minutes | `TestProcessesApply`, `TestScheduledJobApply`, `TestBuildApply`; `process.sh process` (the slice); the browser test (a run ended at its limit) |
| A build, which runs other people's code from npm or PyPI, uses the root command that restarts the process | That command is systemd's own (`ExecStartPost=+`), with fixed arguments and outside the build's sandbox; the build can only succeed or fail. What a build leaves running ends with its cage | `TestBuildApply`; Claude's lab (a background program left by a build) |
| Another project starts, stops or changes a process | systemd takes orders on system services from root only, and the projects' own systemd managers are masked (ADR-0024). In the cage there is no way to reach systemd | `process.sh process-attacks` (stop, kill and restart by the second project, outside its cage: the app's PID stays) |
| A site sends its visitors to another project's app | A site and a path route can only name a web app of their own project, and the agent gives the edge the account that must own the port | `TestAppSitesAndPathRoutes`, `TestEdgeApps` |
| A path route is gone around with `..`, doubled slashes or an encoded path, to reach the site's files or the app where it should not | The edge resolves the path before it matches a prefix, and a prefix matches whole parts only: `/api` is not `/apix` | `TestCheckPrefix`, `TestPathRoutes`; `process.sh process` (`/apix`) |

### Secrets and output

| Threat | Mitigation | Test |
|---|---|---|
| A secret is read from the panel, the API, the audit log or a backup of the database | A secret is sealed with the key-encryption key as it is saved, bound to its project, process and name, and never returned. The stored desired state holds it sealed; it is opened only as it is sent to its server, over mutual TLS. The audit log has names, never values | `TestEnvironment`, `TestDesiredStateOpensSecrets`, `TestDesiredStateRefusesABrokenSecret`; the browser test (not shown again) |
| Another project reads a secret on the server: in a unit, a file, a command line, or a process's environment | It is in a file only root reads, in a folder only root enters, and reaches bubblewrap through a file descriptor. A process's environment is readable to its own user only | `TestProcessesApply` (modes, and nothing in the unit); `process.sh process` (in no unit and no command line); `process.sh process-attacks` (the file and every process's environment refused to the second project) |
| A project shows a false history of its jobs or builds, or reads another project's | Runs are read from systemd's own messages: the journal itself records who wrote each line, so an account's cannot pass for systemd's. A run's output is matched by its unit too, not by its ID alone. What an earlier process of the same name wrote is left out | `TestParseRuns`, `TestScheduledJobRequests`, `TestBuildRequests`; Claude's lab (a forged entry; another job's run) |
| A removed process or project leaves its secrets on the server, or its jobs on their schedule, perhaps for a later project of the same name | Removing a process ends its build, its service and its timer, and deletes their files, the one with its secrets included. The agent tries again until it is done | `TestProcessesDelete` (with sealed secrets), `TestBuildDelete`, `TestScheduledJobApply`; `process.sh process-gone` (a project removed while its apps, a build command and two jobs were there) |
| Output holds what the panel would run, or more than an answer can hold | The panel shows output as text. A line is cut at 900 bytes, an answer at 1000 lines, and text that is not UTF-8 is made safe | `TestParseJournal`; `Processes.test.tsx` |

### Runtimes

| Threat | Mitigation | Test |
|---|---|---|
| A tampered Node.js is installed as root, for every project | The agent takes releases from nodejs.org, checks the list of checksums with `gpgv` against the releasers' keys pinned in the agent, and each download against the list. It never goes back to an older release. The archive is unpacked in a new folder, and an entry or a link that leads out of it stops the installation | `TestNode`, `TestPinnedKeys`; the browser test installs from nodejs.org |
| A project changes a runtime that others use | `/opt/innkeeper/runtimes` is root's, and read-only in the cage | `TestNode` (modes) |
| A runtime keeps a known hole | The agent looks for a newer release of each Node.js line daily and restarts its processes on it. Python and PHP are packages, updated with the server's | `TestProcessesRuntimes` |

## Known gaps (accepted for now)

- **On a server without customers, only web apps' ports are guarded.** A program that listens on any other port of the server, such as a debugger (`node --inspect` on 9229), a development server or a Redis of the project's own, answers every project on that server, and a debugger runs what it is told. Once a project on the server is a customer's, the kernel keeps the projects' programs apart on all ports ([customers threat note](threat-note-customers.md)). Linux's abstract Unix sockets stay open to all in any case. The guide warns about both.
- **A port can still be held for a while.** The agent looks every 30 seconds, so an app that crashes while another project waits for its port is down for up to that long. An account that hides a socket that does not listen, for instance in a message between two of its processes, is not found; an administrator then finds the app **Failed** with "address already in use". Refusing the bind itself needs a BPF program, left for after the external audit (ADR-0025, amendment 1).
- **The journal is shared.** What every project's processes write goes to the server's one journal, which drops its oldest entries when it is full. A process that writes enough pushes out other projects' output, and the server's own logs, earlier. systemd limits each service to 10,000 lines in 30 seconds, which is not enough to prevent it. A journal of its own for the projects (`LogNamespace=`) would.
- **A project's processes trust each other.** They run as the same user: one can read another's files and environment, secrets included, and end it. The project is the unit of isolation.
- **Whoever may manage projects can read their secrets**, by running a process or a terminal that prints them. Sealing protects the control plane's database and its backups, not secrets from those people.
- **Secrets can leak through the project's own output.** What a process prints is shown to everyone who may see the project, and is kept in the journal.
- **Outgoing connections are not limited**, as for PHP sites: a compromised app can attack others from the server, or send spam, until ADR-0005's network rules come.
- **Pausing is for all of an account.** While the agent takes a port back, the sites and shells of the account that held it stand still too, for 30 seconds at most.
- **Tried in a container only.** The attacks above ran on 2026-12-22 against installations in Claude's container, on Ubuntu 24.04's and AlmaLinux 9's own packages and systemd (255 and 252), but on Linux 6.18, without SELinux, AppArmor or IPv6. Those, and both systems' own kernels, wait for the server checks, which have not run since 2026-12-18.
