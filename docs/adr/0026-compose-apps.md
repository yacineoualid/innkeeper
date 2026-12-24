# 0026. Compose apps with rootless Podman

- **Status**: Accepted (2026-12-24)
- **Date**: 2026-12-22

## Context

Slice 7 of the [P1 plan](../p1-plan.md) runs Docker Compose files on a project's server. P1's exit needs it: "a Compose app with HTTPS". Slice 8's catalogue installs its container apps through it.

What is decided already:

- **Accounts get containers only through Innkeeper** (ADR-0005, decision 1): the agent writes the units, which always give containers Innkeeper's seccomp profile. Accounts get no Podman socket, and Podman cannot run in their cage.
- **Rootless Podman** needs its setuid `newuidmap`, makes FIFOs and mounts. So it cannot run under no_new_privs, the `mknod` filter or Landlock, and FIFOs in containers can be refused only by the containers' own seccomp profile (ADR-0005's spike).
- **Subordinate IDs** come from Innkeeper, from 1,000,000,000 up, for accounts that use containers only.
- **The accounts' systemd user managers are masked** (ADR-0024). Podman counts on one for its units (Quadlet), its health checks' timers and its helpers' scopes.

What exists since slice 6 (ADR-0025): web apps on loopback ports from 20000 to 29999, which the edge uses only if the project's user accepted the connection; App sites and path routes; sealed secrets that only the server opens; output and history from the journal; agent requests for logs, starts and stops.

Ubuntu 24.04 has Podman 4.9 (in *universe*) with crun 1.14 and slirp4netns; AlmaLinux 9 has Podman 5.8 with crun 1.29 and pasta.

## Decision

1. **A project has container apps.** Each has a name, a Compose file and variables. The panel lists them beside the web apps, with their services, states and logs. A project may have 10, of 20 services each.
2. **The control plane reads the Compose file, and Innkeeper runs what it understands** (Q1).
   - It uses [compose-go](https://github.com/compose-spec/compose-go), the Compose project's own library (Apache-2.0, with nine small dependencies). The file is text of at most 256 KiB; nothing it names is opened (`include`, `extends`, `env_file`).
   - The result is a plain list of services, which the desired state carries. The agent never reads YAML.
   - Everything in the file falls in one of three groups, and the panel shows which, with the service and the key, before the app is saved:

   | | In the file |
   |---|---|
   | **Used** | `image`, `command`, `entrypoint`, `environment`, `ports`, `expose`, `volumes`, `depends_on`, `healthcheck`, `restart`, `user`, `working_dir`, `hostname`, `init`, `read_only`, `tmpfs`, `shm_size`, `stop_signal`, `stop_grace_period`, `cap_drop`, memory and process limits, `configs` with inline content |
   | **No effect, and said so** | host ports and addresses in `ports` (decision 6), `container_name`, `labels`, `networks` (an app has one network, on which all its services meet), `logging`, `platform`, CPU limits |
   | **Refused, with the reason** | `privileged`, `cap_add`, `devices`, `security_opt`, `sysctls`, host namespaces (`network_mode`, `pid`, `ipc`, `userns_mode`), folders outside the app's own, `/var/run/docker.sock`, external networks and volumes, `build` (Q2) |

3. **Each service is a systemd service of the agent's**, without a Compose tool, a Podman daemon or a user manager.
   - `innkeeper-ctr-<account>-<app>-<service>.service` runs `podman run --detach --rm --replace --cgroups=split --sdnotify=conmon --log-driver=passthrough` as the account, in its slice. The container's processes are in the unit's own cgroup, so systemd sees them, limits them and ends them, and their output goes to the journal under the unit's name.
   - The memory and process limits are the unit's (`MemoryMax=`, `TasksMax=`), inside the account's.
   - **One more unit per project**, `innkeeper-ctr-<account>.service`, holds what its containers share: Podman's namespaces and its network helper. Every service needs it. Without it these belong to whichever service started first, and die with it (lab).
   - A new container replaces the old one at each start; nothing is kept in a container. A change to the file restarts the services it changes.
4. **Podman has a world of its own, out of the project's reach.**
   - Its storage is `/home/.innkeeper/containers/<account>`: the account's, mode 0700, on the homes' file system, so that quotas can count it. No code of the project sees it: the cage, SSH, PHP and processes see only the project's own home. An account that could write there, or in `~/.config/containers`, could give its containers another seccomp profile, or have Podman start other programs.
   - Its configuration is root's, in `/etc/innkeeper/containers`: the seccomp profile, crun, no events, and no user configuration.
   - The units give Podman a view like PHP-FPM's: only this project's home, a read-only system, a `/tmp` of their own, and a written `/etc/passwd`. `/etc/subuid` and `/etc/subgid` in that view hold this account's range alone; the server's own files stay as they are.
   - The control plane gives a project its range of 65,536 IDs with its first container app: 17,500 ranges per server, from 1,000,000,000 to 2³¹.
5. **What a container gets**: Podman's default capabilities, inside its user namespace; Innkeeper's seccomp profile, which is Podman's without `mknod`; no_new_privs; root in the container is the project's user on the server, and other users are IDs of its range. On AlmaLinux, SELinux's policy moves Podman and the containers into their own domains when systemd starts Podman directly, so these units, unlike the others, set no context. ADR-0005's spike saw SELinux refuse that move from `unconfined_service_t`, which this avoids; the server checks must confirm it.
6. **Networks and ports.**
   - Each app has a network. Its services get fixed addresses, and find each other by name through `/etc/hosts`, so no DNS server runs for them.
   - Each port in `ports` or `expose` gets a port of the server's from Innkeeper, on `127.0.0.1`, from the same range as web apps, with the same three guards (ADR-0025, decision 3). An App site or a path route can choose a container app's service and port where it now chooses a web app.
   - The host port in the file is not opened: two apps cannot then want the same one, and nothing bypasses the edge.
   - What containers send leaves as the project's user, so the rules for its other processes hold. They cannot reach what listens on the server's loopback only.
7. **Data.**
   - **Named volumes** are Podman's, in its storage. They keep an app's data across restarts and updates. Backups (slice 9) take them; the file manager does not show them.
   - **Folders**, such as `./config:/etc/app`, are in `~/containers/<app>/`, which the file manager opens. The agent, as root, opens each one beneath the app's folder without following links, and mounts it in a folder of root's, which is what Podman gets. So a link put in its place, before or after, leads nowhere (lab).
   - Removing an app asks whether its volumes go too, and shows their size. Its folder stays.
8. **Variables and secrets.** `${NAME}` in the file is filled from the app's variables, which are settings or secrets as in ADR-0025, decision 6. A secret may be used in `environment` only: there the control plane leaves a mark, and the server fills it in. The file stored and shown never holds a secret. On the server, values reach Podman on standard input and in its environment, not on a command line.
9. **Order and health.**
   - `depends_on` becomes the units' order. With `service_healthy`, a unit counts as started once its health check passes; with `service_completed_successfully`, once it has ended well.
   - **The agent runs the health checks**, by starting `podman healthcheck run` in the service's own cgroup: Podman's own timers need a user manager, and Podman 5.8 refuses to start a container that has one (lab). A service that fails its check shows **Degraded**; as in Compose, it is not restarted for it.
   - `restart` becomes the unit's, with ADR-0025's limits on a crash loop. Without it, a service that ends with an error is started again, as nobody watches a server's terminal, and one that ends well shows **Finished**.
10. **Images.**
    - From any registry over HTTPS (Q4). Podman downloads them as the account, into its own storage, so an image that two projects use is there twice.
    - The digest of what was downloaded is kept and shown. A restart uses the same image; **Update images** downloads the newest of each tag and restarts what changed (Q5).
    - A project may have logins for registries, with sealed passwords. Docker Hub allows 100 downloads in 6 hours from an address without a login, and [200 with a free one](https://docs.docker.com/docker-hub/usage/pulls/). A refusal for this reason is shown as such, and is not tried again at once.
    - Images no app uses are removed after an update.
11. **Podman comes from the distributions** (Q3), installed by the agent with a server's first container app.
12. **Audit**: creating, changing and removing apps, names of variables, registry logins, updates of images, starts, stops and restarts.
13. **Server checks**, on both systems:
    - an app of a web service and PostgreSQL, with a secret, a volume and a folder, served through the edge on a domain and a path; it waits for the database, and keeps its data over a restart and an update;
    - what a container sees and may do: its user, its ID range, no `mkfifo`, no new privileges, no other project; under SELinux and AppArmor;
    - attacks: links in the app's folder to `/etc`, to another home and to Podman's storage; another project connecting to the app's port, reading its secret and its storage; the project itself reaching Podman's storage from a shell; every refused key of decision 2;
    - removing the project leaves no process, file, mount or ID range.
14. **Pull requests:**
    1. container apps, the Compose reader, variables and registry logins in the contract, the store, the panel and the desired state;
    2. the agent: Podman, ID ranges, units, networks, folders, health, logs and controls;
    3. the edge's sites and routes to services, and image updates;
    4. a threat note, the guide, and the attacks in the server checks.

**Not in this slice**: building images; ports open to the internet without the edge, such as a game server's; a shell in a container; the project's own MariaDB and PostgreSQL from a container, which listen on loopback; Docker Engine, which the plan has as an option for personal servers.

## Questions for the owner

The owner took all six recommendations on 2026-12-22.

| | Question | Recommended and decided |
|---|---|---|
| Q1 | **What of a Compose file runs.** (a) What Innkeeper understands, with everything else refused or marked as without effect, before the app is saved (decision 2). (b) The whole file, through Docker Compose and a Podman socket per project. (c) No Compose file: services filled in a form. | **(a)**. Most published files use little of the format. (b) hands the file `privileged`, host folders and the seccomp profile, which ADR-0005 keeps from accounts. (c) would make people rewrite what every project publishes. |
| Q2 | **`build:` in a file.** (a) Images only for now. (b) The server builds them, from the app's folder. | **(a)**. Your own code can run as a web app with a build command (slice 6), or as an image built elsewhere. Building belongs with deploys from Git, which the plan has in P6. (b) adds about one pull request, and builds can take a small server's memory. |
| Q3 | **Where Podman comes from.** (a) The distributions: 4.9 on Ubuntu, 5.8 on AlmaLinux. (b) A newer one that Innkeeper builds and ships. | **(a)**. The lab ran the same design on both. Ubuntu's is in *universe*, which gets security updates from the community on a best-effort basis, or from Canonical with Ubuntu Pro. As it runs as the project's user, a flaw in it gives no more than that user's rights. (b) would make each fix of Podman, crun and their helpers an Innkeeper release. |
| Q4 | **Which images may run.** (a) Any, from any registry, with a project's own logins. (b) Only from registries that an administrator lists. | **(a)** on a personal server, where whoever adds an app may run any program anyway. (b) comes with the plan's multi-tenant containers in P6. |
| Q5 | **Updating images.** (a) By hand, with **Update images**; the digest stays the same until then. (b) Every night by itself. | **(a)**. A new image can need a new database version or a changed file, and P1 has no backup before an update until slice 9. (b) can follow then, as an option. |
| Q6 | **Disk quotas**, which the plan has in this slice. (a) In a slice of their own, before P2 brings customers, with everything here laid out for them. (b) Here. | **(a)**. They concern every project, not containers alone. Turning them on needs the homes' file system offline: a restart, on most servers (lab). And they need the server checks, which are blocked: Claude's container has no quotas. Until then, one project can fill the disk, as today. |

## Lab (2026-12-22)

In Claude's container: Ubuntu 24.04 under its systemd 255 with Podman 4.9.3, and AlmaLinux 9.9 under its systemd 252 with Podman 5.8.2, each in namespaces of its own (docs/testing.md). Kernel 6.18, without SELinux, AppArmor, IPv6 or cgroup controllers.

| What was tried | Result |
|---|---|
| Podman as the account in a system unit, with decision 4's view, storage and configuration | Runs on both: root in the container is 100000, other users from 1,000,000,000. `mkfifo` is refused. Another account cannot open the storage, and a process with the project's own view does not see it |
| Two services on a network, each in its unit, without a unit for what they share | On AlmaLinux the network helper failed: it lived in the first unit's mounts, whose private `/tmp` had gone with it |
| The same with a unit that holds the namespaces (`podman unshare --rootless-netns`) | On both, each service could be stopped, killed and restarted without the other losing its network; restarting the holding unit restarted both. It takes 42 MiB (slirp4netns) or 70 MiB (pasta) per project; a published port, 5 MiB |
| The published port, from the server | The project's user listens, and owns the far end of an accepted connection, so the edge's check holds |
| Names by `--add-host` and fixed addresses, without Podman's DNS server | The services found each other, also after restarts |
| Health checks | Podman 4.9 logs errors for its missing timers; 5.8 does not start the container. With them off, `podman healthcheck run` works once started inside the service's cgroup, and is refused from any other unit |
| A web service that waits for PostgreSQL 16 to be healthy | Started in 1.2 s and 1.8 s, PostgreSQL included, whose data outlived a restart. Stopping it took 0.4 s, with PostgreSQL's own clean shutdown |
| A folder of the home that is a link to `/etc`, `/run` or Podman's storage, given to Podman as it is | The container saw the server's `/etc` and `/run`, and could write in the storage |
| The same folder opened and mounted by root first | The container saw the real folder, also when the account swapped it for a link afterwards. The mount reached containers of a project that already ran |
| From a container to the server | Nothing on loopback; what listens on every address, yes, as for any account |
| A secret by name, with its value in Podman's environment | In the container, with its line breaks; in no command line |
| SELinux's policy on AlmaLinux, read without running it | `init_t` starting Podman moves to `container_runtime_t`, which may start `container_t`. `container_t` may write `container_file_t` and has no rule for `user_home_t`, so folders and the storage need labels |
| ext4's quotas on a mounted file system | Refused: "may only be changed when the filesystem is unmounted". XFS takes them as a mount option, for `/` at boot |
| Docker Hub without a login | Refused after a few downloads; Claude's container probably shares its address with others. Podman tried three times, over a minute, before it said so |

Not tried: limits on memory and processes, SELinux and AppArmor, quotas, and real published apps, for the server checks.

## Amendment (2026-12-22): what running it changed

The owner accepted these changes on 2026-12-22.

The agent's part was built and tried on the same two systems, with real images. The design holds. These points of the decision change:

| Decision | As written | Now | Why |
|---|---|---|---|
| 3, the project's unit | `podman unshare --rootless-netns` holds the shared network | A tiny container that never ends (`catatonit`, from the distributions) holds it, on a network of its own | Podman 4.9 takes the shared network down with the last container, whatever else holds the namespaces. It also takes less memory: 2 to 14 MiB instead of 42 to 70 |
| 3, the output | `--log-driver=passthrough` | `--log-driver=journald`; a container's lines are found by its name | Many images link their log files to `/dev/stderr`, which cannot be opened when it is the journal's socket. WordPress's Apache did not start |
| 3, the names | `innkeeper-ctr-<account>-<app>-<service>.service` | `innkeeper-ctr-<account>-<app>.<service>.service`, and a dot or underscore in every container's, network's and volume's name | Podman also takes the start of an ID for a name, so `podman rm db` could match another container |
| 3, memory and processes | The unit's `MemoryMax=` and `TasksMax=` | The container's own, `--memory` and `--pids-limit`, inside the account's | Under a small limit of the unit's, Podman itself would be ended. Programs such as databases also read the limit of their own control group |
| 6, names | `/etc/hosts` from `--add-host` | One file for the app's network, mounted in its containers | A new service is known to the others without restarting them |
| 6, the internet's names | Not said | Containers ask Podman's network helper, which asks the server's own resolver | Podman lists Google's name servers when the server's is on loopback, as on Ubuntu |
| 8, values | On standard input and in Podman's environment | In a file that root hands over as the service starts and removes once it runs; a value with line breaks, or a very long one, as a Podman secret | A variable named like one of Podman's own, such as `CONTAINERS_CONF`, would change what Podman does. Rootless Podman does not see systemd's credentials: it works in the mounts of the project's first Podman process |
| 9, order | A unit counts as started once its health check passes | The unit that waits does the waiting, as its first step | A slow or failing check would else hold the start of the service that it checks, and its restart |
| 9, checks | `podman healthcheck run` | `podman exec` with the check's command, which the agent ends when it takes too long | Podman 5.8 has no health check to run once its own are off |

And one more, found on a fresh installation: Podman 4.9 can stay stuck on its record of a process that has ended. Each start removes such a record first.

Still not tried, for the server checks: SELinux and AppArmor, limits on memory and processes, IPv6.

## Second amendment (2026-12-22): what the security review changed

The owner accepted these changes on 2026-12-22.

The review of the fourth pull request attacked container apps on both systems. The design holds, but these points of the decision were not enough or not true:

| Decision | As written | Now | Why |
|---|---|---|---|
| 4, what the project's code sees | "No code of the project sees" Podman's storage: PHP has only its home | PHP-FPM also gets a user namespace of its own (`PrivateUsers=yes`) and an empty `/run/innkeeper` | It runs as the same user as the containers and saw their processes. Through `/proc/<pid>/root` it could read their files and secrets, and write in Podman's storage |
| 5, the filter of system calls | Podman's, without `mknod` | Also without namespaces inside the container, as in Docker's own filter | Podman lets every container make a user namespace, in which a process has every capability and reaches much more of the kernel |
| 3 and 8, the command | In the unit, as arguments of `podman run` | In a file that only root reads; the unit names variables | Every account can read a unit, and people write tokens in commands |

And three faults of the implementation, which the decision did not foresee:

- **A start that is cut short** while Podman makes the container's network left the service's address taken for good, and a network that answered for it. Each start now removes both first.
- **The agent did one thing at a time**, so one project's slow containers held up every other project. It now works on each project's containers beside everything else, eight projects at once.
- **Four health checks at a time for the whole server** became two per project.

What this costs: images that need namespaces of their own do not run, as with Docker's defaults. Chromium's sandbox is the usual example; it has a switch for containers.

## Consequences

- **The agent manages more**: a unit per service and one per project, networks, mounts, ID ranges, images and health checks. A project's removal ends its slice and removes files that belong to its ID range, as root.
- **A new kind of process runs outside the cage**: Podman itself, as the project's user, without no_new_privs. It takes only what Innkeeper writes, and images, which it unpacks in its user namespace. A flaw in it, or an escape from a container, gives what the project's user has outside the cage: no other home and no secret, but the server's world-readable files.
- **Files that a container writes as another user** than root belong to its ID range. In the app's folder, the project cannot change them in the file manager. The guide recommends named volumes for data.
- **A single file mounted from the folder** keeps its old content for a running container when the file manager saves it, as a save replaces the file. The guide says to restart the service, as with Docker.
- **compose-go** is a new dependency of the control plane, which reads files that people paste. It is given text only, of a bounded size, and opens nothing.
- **The systems' networks differ** (slirp4netns and pasta), so the server checks matter on both.

## Alternatives considered

- **`podman-compose`, or Docker Compose with a Podman socket per account**: runs the files unchanged, but gives the file everything Podman can do, and keeps the state in a tool of its own rather than in the desired state.
- **Quadlet**, Podman's own systemd generator: for accounts it needs the user managers that ADR-0024 masks; the units here are close to what it writes.
- **One pod per app**: one network namespace, so two services could not listen on the same port.
- **Networks made by root**, with bridges and veth pairs: faster, and rules per app, but it needs forwarding, NAT and peace with ufw, firewalld and Docker on every server. The edge's owner check would not work either.
- **Rootful Podman or Docker Engine** with user namespaces: a daemon or containers started by root, shared by all projects.
