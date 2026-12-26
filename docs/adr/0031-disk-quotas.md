# 0031. Disk quotas

- **Status**: Proposed (its four questions were decided by the owner on 2026-12-24, all as recommended; merging it accepts it)
- **Date**: 2026-12-24

## Context

Slice 12 of the [P1 plan](../p1-plan.md) asks for a disk limit for each project that counts its containers too, and for the space it takes to be shown. Today a project can fill the disk. Then the databases stop, and with them every site and the panel. An alert at 90% is all there is (ADR-0029).

ADR-0005 decided how: the kernel's **project quotas**, on the file system that holds the homes. Its spike showed that they count what containers write. It left open how a server gets them. For this design, Claude tried that on GitHub's runners, in virtual machines with the makers' own cloud images ([the trial](#the-trial)).

What shapes the design:

- **They cannot be turned on while the server runs.** ext4 refuses for a file system that is mounted, and XFS ignores the wish. Most servers have one file system for everything, so it takes **a restart**.
- **On Ubuntu, quotas could keep a server from working.** ext4 needs a part of the kernel for quotas, the module `quota_v2`. Ubuntu's kernel for virtual servers leaves it out: it is in the package `linux-modules-extra`. A kernel without it cannot open such a disk for writing ([the kernel's code](https://github.com/torvalds/linux/blob/v6.8/fs/ext4/super.c#L6671)), and nothing on the server would work. An update that brings a kernel without the module would be enough.
- **A file's owner may take it out of the quota.** [The kernel allows that](https://github.com/torvalds/linux/blob/v6.8/fs/ioctl.c#L603) to programs in the server's own user namespace, and to none in another. Everything of a project runs in the cage or in a container, and both have a namespace of their own.
- **Databases are not in the homes.** MariaDB and PostgreSQL keep them in folders of their own, under their own users.

## Decision

### Turning them on

1. **From the console, with a restart that the owner starts** (Q1). The server's page says whether it has disk limits. **Turn on** prepares them and then offers **Restart now**, or later by hand. It says before that the sites are away for about a minute. After the restart the page says that they are on, or why not. Owners and system administrators may do it, with a fresh passkey.
2. **On XFS** the agent adds `rootflags=prjquota` to the kernel's command line. If the homes have a disk of their own, the option goes into `/etc/fstab`.
3. **On ext4** a small script does it early in the start, before the disk is opened. It runs at every start and **makes the disk fit the kernel**:
   - quotas are wanted and this kernel can do them: they are turned on;
   - this kernel cannot: they are turned off, and the server starts without limits.

   Whatever goes wrong in the script, the server goes on starting. In the trial, a server whose module had been taken away started normally, and had its quotas again once the module was back.
4. **The module comes with each kernel.** Where it is missing, the agent installs the package with it, also for a kernel that an update brought. If that fails, the console says that the next start will be without limits.
5. **Where it does not work, nothing changes**: on another file system such as Btrfs, on a server that starts without an initramfs, or with a kernel that has no quotas. The console names the reason.
6. **They can be turned off again** in the same way.

### Limits

7. **A project's limit is one number: its disk space.** It counts the home and the project's containers with their images and volumes. The number of files is limited along with it, to one for each 16 KiB, as ext4 has them. People see that number only when it is the one that runs out.
8. **A new project has no limit of its own** unless one is entered (Q2). It can be changed at any time and holds at once, also below what is used: then nothing more can be written.
9. **The last part of the disk is not for projects** (Q3): 5% of it, at least 2 GiB and at most 20 GiB. For projects without a limit, the agent sets the kernel's limit once a minute to what they use and what is free above that reserve. So no project can fill the disk and stop the databases, though nobody set a limit. *(As built: every ten seconds, and for projects with a limit too, as that may be more than the disk has left.)*
10. **Databases are shown and not limited** (Q4). Their size stands beside the project's disk space, and is measured once an hour. *(As built: the server is asked when somebody opens the project's page.)*
11. **The agent speaks to the kernel itself.** No package such as `quota` is needed. On ext4 it also tells the kernel at every start to enforce the limits and not only to count. The mark of a project's files is its user ID. New files inherit it from their folder, and files that exist get it once, without following links. *(As built, PHP's `/tmp` is a folder with that mark too: the server's own would be a way around the limit.)*

### What people see

12. **The project's page**: "3.2 GB of 10 GB", with the number in the charts, and the size of its databases. The console's list of projects can be sorted by it.
13. **An alert when 90% of a limit is used**, again when it is full, and over under 85%. It goes by email like the others.
14. **When a project is full**, its programs cannot write. Linux says "Disk quota exceeded" on ext4 and "No space left on device" on XFS. The project's page says what that means and what helps. What Innkeeper does for the project says so before it starts: an update of WordPress, a restore, an install. Its backups go on, as they are kept elsewhere.
15. **On a server without quotas**, limits can be entered and are kept. Beside each it says that they do not hold on this server yet, with the way to turn them on.

### In the server checks

16. Both systems in a virtual machine: turned on through the console, restarted, a project stopped at its limit from PHP, from a process, over SFTP and from a container; a try to leave the quota from each; and on Ubuntu, a kernel without the module.

**Not in this slice**: limits on databases; limits for each mailbox, which come with email in P2; plans with a disk limit, which come with commerce in P3; and limits on reading and writing speed, which ADR-0005 has for shared servers.

## Pull requests

1. This design, with the trial.
2. Turning them on and off: the agent, the script, the kernel's module, the restart, and the server's page.
3. Limits, marks, the reserve, and the space used in the panel and the charts.
4. The alert, the size of databases, messages when a project is full, the threat note, the guide, and the server checks.

## Questions for the owner

Decided on 2026-12-24, all as recommended.

| # | Question | Recommendation |
|---|---|---|
| Q1 | **When does a server get its quotas?** (a) When the owner turns them on in the console, which offers the restart. (b) At install: the installer prepares them and asks for a restart at the end. | **(a)**. The install stays as short as it is, and nobody has to restart a server before having seen anything. The console suggests it while the server is still empty. |
| Q2 | **The limit of a new project.** (a) None, unless one is entered. (b) 10 GB. | **(a)** on a personal server: the disk is the owner's own, and the reserve (Q3) protects the server. Servers with customers get their limits from plans, in P2 and P3. |
| Q3 | **A reserve that projects cannot use.** (a) Yes: 5% of the disk, from 2 to 20 GiB. (b) No, only limits that somebody set. | **(a)**. It solves the worst case on every server that has its quotas on: a log or an upload that runs wild no longer stops the databases and the panel. |
| Q4 | **Databases.** (a) Their size is shown, and not limited. (b) They count towards the limit, and a project over it can no longer write to them. | **(a)** for now. A database that suddenly refuses to write breaks a shop in the middle of an order, and its files are not in reach of the kernel's quotas. |

## The trial

On 2026-12-24, on GitHub's runners with KVM: [`spikes/quotas`](../../spikes/quotas/README.md).

| What was tried | Ubuntu 24.04, ext4, kernel 6.8 | AlmaLinux 9.9, XFS, kernel 5.14, SELinux enforcing |
|---|---|---|
| Turned on while the server runs | Refused | Ignored |
| Turned on with one restart | Yes, by the script in the initramfs | Yes, by the kernel's command line |
| What it added to the start, with 430,000 to 500,000 files | 0.3 s | 0.9 s |
| A project with a limit of 64 MiB writes 100 MiB | Stopped at 64 MiB, but only after ext4 was told to enforce, which works while it runs. Before, it only counted | Stopped at 64 MiB |
| It makes 2,000 files with a limit of 1,000 | Stopped at 1,000 | Stopped at 1,000 |
| Another project writes meanwhile | Not affected | Not affected |
| Root writes into a full project | It can | It cannot |
| A project's file is given another mark by its owner | Works | Works |
| The same from a user namespace, as in the cage | Refused | Refused |
| A folder that no longer passes the mark on, from a user namespace | Refused | Refused |
| The module `quota_v2` taken away, then a restart | The script turned the quotas off, and the server started as usual. With the module back, they were on again | Not needed: it is built in |
| Turned off again | With one restart | With one restart |

The second pull request tried its own code on six kinds of servers, each with two restarts and one more for the module: both systems as their makers have them, with the other file system, and with the homes on a disk of their own (`test/server/quotas.sh`). That found one fault: on a disk of its own, the script and systemd's check of the disk ran at the same time, and either could fail. The script goes first now. Later the same check found another: udev, which gives disks their names, read the disk while the script wrote to it, and systemd then started the server without `/home`. The script holds the disk's lock now, and udev waits for it.

Not tried: large disks with millions of files, and the kernels of Amazon, Google and Azure.

Ubuntu 24.04's packages were read too. The kernels' own packages have `quota_v2` from 7.0 on, for servers and for Amazon, Google, Azure and Oracle. Up to 6.17 they do not, and it is in `linux-modules-extra`. Kernel 6.8 is what a new virtual server has.

## Alternatives considered

- **Quotas for each user**, which ext4 can turn on while it runs. Files in containers belong to 65,536 other users, each with a quota of its own. A container could take that many times the limit.
- **A disk of its own for the homes, in one big file.** No restart is needed, on any file system. But the split between projects and the rest is fixed on the first day, existing projects need their space twice for the move, and a failure in the file is a failure of all projects.
- **Measuring and then stopping a project.** Reading through all files takes minutes and a disk is filled faster than that.
- **`prjquota` in `/etc/fstab` for ext4.** If the quotas are off for once, the disk can no longer be opened for writing. The agent asks the kernel instead, after the start.
- **Doing without the restart** by changing the disk's description while it is in use. ext4's own tool refuses, for good reasons.

## Consequences

- The agent can restart a server, on the word of an owner or a system administrator. Nothing else in Innkeeper may, and the audit log has it.
- Innkeeper adds a script to the start of Ubuntu servers. It is the first thing of Innkeeper's that could keep a server from starting, so its check in a virtual machine is not optional.
- A project that moves files between its folders notices nothing. Moving files into a home from outside copies them.
