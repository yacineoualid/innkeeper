# Threat note: container apps

This note covers the apps that a project runs from a Compose file, as P1's slice 7 ships them ([ADR-0026](../adr/0026-compose-apps.md), [guide](../admin/container-apps.md)): how the file is read, what the containers may do, their images, storage, networks, ports and secrets. It builds on the isolation of accounts ([threat note](threat-note-isolation.md)), on the guards of apps' ports and on the environment's secrets ([threat note](threat-note-processes.md)), and on the agent's desired state and requests ([nodes threat note](threat-note-nodes.md)). It is listed for the external security audit.

What runs in a container is other people's code: the image's, which the project's owner chose, and whatever gets in through its holes. The note therefore assumes that a container is hostile to its project's home, to the other projects and to the server.

## Assets

- **The server**: root, which writes the units, opens the folders and installs Podman; the kernel, which all containers share.
- **The other projects**: their homes, containers, ports and secrets.
- **The project itself**: its home and sites, which its containers need not see, and its containers' data and secrets, which its sites' code need not see.
- **Availability**: containers share the server's CPU, memory, disk, ports and journal, and the agent's time.

## Threats and mitigations

### The file

| Threat | Mitigation | Test |
|---|---|---|
| A Compose file asks for the server's own rights: `privileged`, `cap_add`, `devices`, `security_opt`, `sysctls`, the server's namespaces, its Docker socket or its folders | The control plane reads the file and passes on a plain list of what Innkeeper knows. Everything else is refused, a key it does not know included. The agent checks the list again, and has no way to express those rights | `TestRefused`, `TestEveryKeyHasARule`, `TestCheckApp`; the browser test (24 files sent to the API, each refused) |
| The file has the control plane open its own files, or reach another server (`env_file`, `extends`, `include`, `configs` with a `file`) | Nothing that the file names is opened | `TestRefused` |
| A small file that becomes a huge one, or never ends | 256 KiB at most. Its size with everything filled in, its services, ports and time are bounded | `TestBounded`, `TestReadAtOnce` |
| A name, command or variable in the file becomes a systemd directive, or an option of Podman's | Names are checked against short patterns. Commands go to systemd as variables in a file, variables to Podman in another; neither is parsed as part of a unit | `TestLoadRefusesNames`, `TestNames`, `TestUnitFile`, `TestWords`, `TestQuoteSystemd`, `TestSplitEnvironment` |

### What a container may do

| Threat | Mitigation | Test |
|---|---|---|
| A container's root is the server's root | Podman runs as the project's user, without a daemon. Root in the container is that user on the server; its other users are IDs of a range that no other project has, and that own nothing outside the project's storage | `TestEnsureAccount`; `container.sh container` (every process is the account's or of its range) |
| A process in a container gains rights, or uses a rarely used part of the kernel | No new privileges, Podman's default capabilities inside its user namespace only, and Podman's filter of system calls without two things that it allows: `mknod`, so that no FIFO appears in a site (ADR-0017), and namespaces inside the container, as in Docker's own filter | `TestSeccomp`, `TestUnitFile`; `container.sh container` (`NoNewPrivs`, `Seccomp`; `mkfifo`, a mount, a user namespace and a kernel setting are refused) |
| It reads the project's home, other projects' files or the server's | It has its image, its volumes and the folders in its file. Podman itself runs in a view with this project's storage only, a read-only system and a written `/etc/passwd` | `TestUnitFile`; `container.sh container` (no home, no folder of Innkeeper's, no process of the server's) |
| It connects to what listens on the server's loopback, such as the panel, the databases or other projects' apps | A project's containers have a network of their own, and Podman's network helper gives no way to the server's loopback: that is Podman's default, and Podman reads Innkeeper's settings only. What they send leaves as the project's user, so the rules on apps' ports hold for them | `TestEnsure`; `container.sh container` (the panel's port on `127.0.0.1`, on the helper's own addresses and on the server's public one, with a control that it answers on the server) |
| It takes the server's CPU, memory or processes | All of a project's containers, their downloads and health checks are in its slice, with its limits, and a limit of a service's own inside that. A service that ends again and again waits 5 minutes after five times | `TestUnitFile`; `container.sh container` (the slice, the service's memory limit) |
| A service stays down after a crash or a restart at the wrong moment | Each start first removes what an earlier one left: the container, its address in Podman's list, and its network | `TestFreeAddress`, `TestFreeNamespace`; `container.sh container` (ten starts that are killed at a random moment, and no address that two of the project's networks have) |

### The project's own folders and code

| Threat | Mitigation | Test |
|---|---|---|
| The project puts a link in its app's folder, before or after the start, so that root mounts `/etc`, another project's home or Podman's storage into a container | The agent opens the folder beneath the app's own, component by component, without following a link, and mounts what it opened in a place of root's. That is what Podman gets | `TestPrepareRefusesLinks`; `container.sh container-attacks` (links to `/etc`, to another home, to the storage and to the project's sites; a folder swapped while the container runs) |
| A hole in one of the project's sites gives its containers' data and secrets away, or changes what they run | Podman's storage is outside the home. No code of the project's sees it: the cage has no `/home/.innkeeper` and its own processes only. PHP-FPM, which runs as the same user, has a user namespace of its own, so that it cannot look into other processes through `/proc`, and an empty `/run/innkeeper` | `container.sh container-attacks` (from the cage and from a PHP site, with controls that outside them the account reads the storage) |
| A volume that is put back from a backup makes root write outside the project's storage, or gives a container's files to a user who may do more | It is unpacked by root of the project's containers, who is the project's user on the server and sees their storage only. The owners in the backup are translated to users of those containers; any other number becomes the containers' root. Root of the server only makes the folder for it and has it take the old one's place, on open folders and without following a link | `TestOwners`, `TestUnpackVolume`, `TestRestoreApp`; `restore.sh restore-app-back` |
| A container writes to its volume while it is swapped, and loses or mixes data | The app is stopped first, and nothing starts it before the data is in place: not the agent, a restart from the panel, nor the server after a crash | `TestRestoreApp`, `TestRestoreAppGoesOn`, `TestHaltWaits` |
| The project's own settings change how Podman runs (`~/.config/containers`, `CONTAINERS_CONF`) | Podman has a home of its own and reads root's configuration only. The app's variables go to the container, never into Podman's environment | `TestSplitEnvironment`, `TestUnitFile` |

### Other projects

| Threat | Mitigation | Test |
|---|---|---|
| Another project connects to a container's port, takes it while the app is down, or keeps it | The same three guards as for web apps: the rule on who may connect, the edge's check of who answers, and the agent, which takes the port back ([threat note](threat-note-processes.md#the-ports)). Ports are opened on `127.0.0.1` only | `TestContainerPorts`, `TestTakePorts`; `container.sh container-attacks` (refused on every address; twelve processes that take the port of a killed app never get a visitor, and lose it) |
| Another project reads a container's files, environment, command or logs | The storage and `/run` folders are the account's, mode 0700; a process's environment and root are its user's only. What a container runs and its variables are in files that only root reads: units, which everyone can read, hold names of variables | `TestWriteService`, `TestUnitFile`; `container.sh container-attacks` (the storage, the files, every process, the units and what systemd tells) |
| Another project stops or changes a container | systemd takes orders on system services from root only | `container.sh container-attacks` (stop, kill and restart: the PID stays) |
| A site sends its visitors to another project's container | A site or a path can only name a service of its own project. The control plane checks it under a lock, so that the app cannot go at the same moment | `TestContainerSites`, `TestSiteWhileAppGoes` |
| One project holds up the agent: a registry that sends nothing, a container that takes an hour to stop, a health check that never ends, Podman starved by the project's own limits | Each project's containers are worked on beside everything else, one lane per project and eight at once. Downloads are in the background, for an hour at most, and any other command of Podman's for half an hour. A project has two health checks at a time, each with its own limit | `TestWorkerLanes`, `TestWorkerManyLanes`, `TestContainerChecksPerAccount`, `TestContainerHealth` |

### Secrets

| Threat | Mitigation | Test |
|---|---|---|
| A secret is shown again, or is read in the control plane's database or its backups | Sealed as those of web apps are, and never returned. The file that is stored has the secret's name only, and a mark in the desired state where its value goes | `TestSecretsStayOut`, `TestContainerApps`, `TestRegistryLogins` |
| A secret ends up where others read it: in a command line, a label, a health check | A secret may stand in `environment` only; elsewhere the file is refused | `TestSecretsStayOut` |
| A secret is read on the server | Its file is root's. It is handed to Podman in a folder of the project's outside its home, just before the start and once other services are ready, and removed as soon as the container runs | `TestPrepare`, `TestWaitThenPrepare`, `TestAppUpdate`; `container.sh container` (in no unit and no command line; nothing left where it was handed over) |
| A registry's password reaches another registry, or the containers | The logins' file is root's. A copy is there for Podman during a download only, and Podman sends each registry its own login | `TestContainerImages`, `TestRegistryLogins` |

### Podman, images and removal

| Threat | Mitigation | Test |
|---|---|---|
| Podman itself is tampered with, or keeps a known hole | It comes from the distribution's signed packages, and is updated with them | `TestEnsure` |
| An image is changed on its way, or changes without anyone's doing | Downloads are over HTTPS and checked against their digest. A service runs the image by its ID: a restart uses the same one, and only **Get newer images** brings another. The panel shows the digest | `TestContainerImages`, `TestContainerImageUpdate` |
| A removed project leaves containers, data or an ID range that a later one gets | Removing a project ends its containers and deletes their storage as root, in a view that shows this project's storage only and without following links. A range of IDs is given out again only once the agent has said that the project is gone | `TestContainerAppDelete`, `TestRemoveStorage`; `container.sh container-gone` (no unit, file, mount or process, and no file of its ID range) |

## Found in this review

The review of 2026-12-22 found these, which are fixed:

- **PHP reached the project's containers.** It ran as the same user and saw their processes. Through `/proc/<pid>/root` it could read their files and environment, and write in Podman's storage. A hole in a WordPress site was a hole in every container of the project.
- **One project could hold up the agent.** Containers were stopped and started one after the other for the whole server. A service with a stop time of 5 minutes, or a project with little CPU, delayed every other project's changes, and four slow health checks everyone's checks.
- **Commands were readable by every account.** They stood in the units. Secrets are refused there, but people do write tokens in commands.
- **A container could make a user namespace of its own**, in which a process has every capability and reaches much more of the kernel. Docker's filter refuses it, Podman's does not. It is now refused.
- **A start that was cut short could end a service for good.** If a restart, a stop or the memory limit came while Podman made the container's network, Podman kept the service's address taken, and every later start failed. The half-made network stayed too, and answered for the same address. Another project that takes ports could bring this about. Each start now clears both first.
- **A waiting service's environment lay ready** in a file of the project's user for as long as the service waited for another.
- **A health check that ran too long was ended by its number**, which could have been another process's by then.

## Known gaps (accepted for now)

- **The kernel is shared.** A hole in Linux that a container can reach is a hole in the server, as for every program on it. The filter of system calls, the user namespace and the server's updates make it less likely. Podman itself needs a user namespace, which opens parts of the kernel that ordinary users do not reach; the containers in it cannot make another.
- **Images are trusted as the project chose them.** Nothing checks who made one, or whether it has known holes. A container's data is lost with it: use images from makers you know, and update them.
- **Disk space is limited only where quotas are on**, which takes a restart of the server. Images and volumes count for the project then ([threat note](threat-note-disk-space.md)).
- **The host's own projects reach all that the server reaches**, as for sites and web apps: a compromised container of theirs can attack others, or ask a cloud provider's metadata address (`169.254.169.254`) what it tells to any program on the server. Do not give a hosting server a cloud role with rights. Customers' projects reach neither that nor private networks, and few places where others sign in ([customers threat note](threat-note-customers.md)); what they send has the limits of their plan.
- **The apps of a project trust each other.** They have the same user, and one app's containers can reach another's by address. The project is the unit of isolation.
- **A command line can be seen while it runs** by a program that got out of its cage: `ps` shows every process. Innkeeper keeps commands out of files that others read, and PHP, SSH and web apps see their own processes only. Still, a password belongs in a secret variable, not in `command`.
- **The journal is shared**, with the same limits as for web apps: a container that writes a lot pushes out other output earlier.
- **Eight slow projects can still fill the lanes**, and then other projects' containers wait. Sites, databases, web apps and accounts do not.
- **Tried in a container only.** The attacks above ran on 2026-12-22 on installations in Claude's container, with Ubuntu 24.04's Podman 4.9 and AlmaLinux 9's 5.8, but on Linux 6.18, without SELinux, AppArmor, IPv6 or memory limits. Those, and the systems' own kernels, wait for the server checks, which have not run since 2026-12-18.
