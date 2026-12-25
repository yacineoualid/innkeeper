# Threat note: disk space

This note covers the limits on projects' disk space: the kernel's project quotas, the marks on files, the reserve that no project gets, the script that fits an ext4 disk to the kernel at each start, and restarting a server from the console ([ADR-0031](../adr/0031-disk-quotas.md)).

It is listed for the external security audit.

## Assets

- **The disk of the server.** When it is full, the databases stop, and with them every site and the panel.
- **The start of the server.** A mistake in what runs there leaves a server that does not come up.
- **The other projects' files**, which the agent, as root, must not touch while it marks a project's.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| A project fills the disk, and stops the databases and the other projects | The kernel holds each project to its limit, for all files of its home and its containers. Without a limit of its own, it is held to what the disk has left above a reserve of 5% (2 to 20 GiB), which the agent looks at every ten seconds | `TestProjects`, `TestReserve`, `TestProjectsHeld`; `quotas.sh holds`, `quotas.sh project` |
| It fills the disk outside its home | Everything of a project writes in its home, in its containers' storage, or in memory that counts for it. PHP's `/tmp` is a folder that counts too; systemd's private one is on the server's own disk | `TestSyncUbuntu`; `quotas.sh project` (PHP in its site's folder, `/tmp` and `/var/tmp`) |
| It takes its files out of the count, by changing their mark | The kernel lets nobody do that from a user namespace, and the cage, PHP and the containers each have one | `quotas.sh holds` (a try), `quotas.sh project` (a try from the cage; no program of the project in the server's own namespace) |
| It moves files without a mark into its home, or to another project | The kernel refuses to move or link files into a folder with another mark | `TestMarkTree` |
| It uses up the disk's files with empty ones | Files are limited along with the space, to one for each 16 KiB, and the reserve holds for files too | `TestProjects`; `quotas.sh holds` |
| While the agent marks the files that exist, a project leads it to others' files with a link, or has it wait at a pipe | It opens each file from its folder, follows no links, opens nothing but files and folders, does not wait, and stays on one file system | `TestMarkTree` |
| It has a tree of folders so deep that the agent runs out of memory or open files | The agent stops at 4,096 folders in each other. The console says that the project's files are not all counted, and why | `TestProjectsNotMarked` |
| Somebody limits, restarts or changes the start of a server who may not | A limit needs `accounts.manage`. Quotas and a restart need `nodes.manage` and a passkey used in the last 10 minutes. All are in the audit log | `TestDiskSpace`, `TestQuotas`, `TestRestartNode`, `TestConsoleRules` |
| The control plane has a server run something at its start | The agent gets "on" or "off", and has the script itself. No text of the control plane's is in it | `TestUbuntu`, `TestOwnDisk` |
| A new kernel cannot do quotas, and the server does not start | The script turns them off for a kernel without the module, before the disk is opened. Whatever goes wrong in it, the start goes on | `TestScript`; `quotas.sh module` with a restart |

## Found in this review

- **PHP could fill the server's disk through `/tmp`.** Its service had systemd's private `/tmp`, which is on the disk of the system and counts for nobody. Each project's PHP now has a folder of its own for it, beside the containers' storage, where it counts.
- **With a limit under a gigabyte, nothing could be restored.** A restore wanted a gigabyte to spare on the project's part of the disk, which was meant for the server's. It now asks both, each for what it needs.

## Known gaps (accepted for now)

- **Until quotas are turned on, nothing holds.** That takes a restart, so it is the owner's to choose (Q1). An alert tells of a disk that fills up.
- **Databases are not limited** (Q4). A project can fill the disk through MariaDB or PostgreSQL. The overview shows their size, and the disk's own alert comes at 90%.
- **The journal is shared.** What programs print goes to the server's journal, which has a limit of its own for all.
- **Several projects can take a part of the reserve together**, in the ten seconds before the agent looks again.
- **Root is not held on ext4.** What the agent does for a project, such as putting a backup back, may go past its limit. It looks before.
- **Links, sockets and pipes made before quotas came on have no mark**, as the kernel has no way to give them one. They take no space.
- **The first marking takes time** where a project has millions of files. Until it is done, that project has no limit.
