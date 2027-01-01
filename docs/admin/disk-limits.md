# Disk limits

With disk limits on, the server's kernel holds each project to its disk space: its home, and its containers with their images and volumes. Without them, one project can fill the disk. Then the databases stop, and with them every site and the panel. The decisions behind this are in [ADR-0031](../adr/0031-disk-quotas.md).

**Console → Servers → the server → What it does**, at *Disk limits*. Those who may [manage servers](staff-and-roles.md) can change it, with their passkey.

## Turn them on

It takes **a restart of the server**, as its disk has to be prepared before it is in use. That is easiest while the server is still new.

1. Press **Turn disk limits on**. The server gets ready, which takes up to two minutes. Nothing else changes yet.
2. Press **Restart the server…** when it suits you. The sites and apps are away until it is back, usually for about a minute, and so is the panel if it runs there. The page goes on by itself. You can also restart the server later, or at your provider.
3. The page says **No project takes more than it may**.

**Change…**, and then **Turn disk limits off**, works the same way.

## Limit a project

**Projects → Hosting accounts**, **Change limits** beside the project, and then **Disk space (GiB)**. It can be entered for a new account too. Empty means no limit, which is how a new project starts.

- **It counts** the project's home, and its containers with their images and volumes. Its databases are not in it.
- **It holds at once.** A limit below what the project has already takes nothing away: the project just cannot write any more until it has less.
- **It limits files too**, to one for each 16 KiB: 65,536 files and folders for each GiB. The number is shown when it runs out before the space does.
- **A project sees its limit** as the size of its disk: `df` in its terminal, and programs that ask how much is free, such as WordPress.
- **On a server whose disk limits are off** it can be entered as well. It is kept, and holds once they are on.

### The last part of the disk

**5% of the disk, at least 2 GiB and at most 20 GiB, is for no project**, whether it has a limit or not. When the disk is that full, no project can write more, and the databases, the panel and the system go on. An alert tells of a full disk before ([Alerts](monitoring.md#alerts)).

The server looks at this every ten seconds. Several projects that write very fast at the same moment can take a little of the reserve before they are stopped.

### When a project is full

Its programs get an error when they write: "Disk quota exceeded" on ext4, "No space left on device" on XFS. Its sites can still be read. What needs to write fails: uploads, sign-ins, updates, builds.

- **An alert** begins at 90% and gets graver when the project is full ([Alerts](monitoring.md#alerts)).
- **Its databases go on**, as they are not in the limit. So does its [backup](backups.md), which is kept elsewhere.
- **Innkeeper says it before it starts**: a restore and an update of WordPress look whether there is room, and the catalogue warns before an install.

Delete what is not needed, or raise the limit. Both hold at once.

### What a project uses

- **Projects → Hosting accounts**: "3.2 GiB of 10 GiB" for each, and **Sort by** disk space.
- The project's page, under **Overview → All about your plan and its use**: the same, a chart, and the size of its databases.

The numbers come once a minute, from servers with disk limits.

## Where it works

| | |
|---|---|
| File systems | ext4 and XFS. That is what the images of nearly all providers have |
| Homes on a disk of their own, at `/home` | Yes, if the disk is in `/etc/fstab` |
| Servers that are containers, such as LXC or OpenVZ | No: their kernel and disk belong to the machine they run on |
| ext4 made with inodes of 128 bytes, as on disks from before 2008 | No |

The page says why, if a server cannot have them.

## What it does on the server

| The homes are on | What the agent does |
|---|---|
| XFS, as the system's own disk | Adds `rootflags=prjquota` to the kernel's command line: with `grubby` on AlmaLinux, and in `/etc/default/grub.d/90-innkeeper-quota.cfg` on Ubuntu |
| XFS on a disk of their own | Adds `prjquota` to its line in `/etc/fstab` |
| ext4, as the system's own disk | Puts a small script into the initramfs, which runs before the disk is opened. On Ubuntu: `/etc/initramfs-tools/scripts/local-premount/innkeeper-quota`. On AlmaLinux: `/usr/lib/dracut/modules.d/95innkeeper-quota` |
| ext4 on a disk of their own | Has the service `innkeeper-quota.service` run the same script before the disk is mounted |

**The script for ext4 makes the disk fit the kernel, at every start.** ext4 needs the kernel's module `quota_v2` for this. Ubuntu's kernel for virtual servers comes without it, so the agent installs the package `linux-modules-extra` for each kernel, also after updates. A kernel without the module could not write to a disk with quotas. If such a kernel starts anyway, the script turns the quotas off, and the server works as usual, without limits. The card says so. After a start with a kernel that has the module, they are on again.

Each project's files carry its user ID as their mark, by which the kernel counts them. New files get it from their folder. When disk limits come on, the agent goes once through the files that exist, one project after the other. Until it is done with a project, that project has no limit, and its page shows no number. It notes in `/etc/innkeeper/quota/marked.json` what it has been through.

## If something is wrong

- **"Not all files of … are counted":** the agent could not mark a file, and says which. It tries again every ten minutes. Until then the project has no limit.
- **A file moved into a home by root is copied, not moved**, and a program that cannot copy says "Invalid cross-device link". The kernel lets nothing without the project's mark move into its folders.

- **The card says that a restart did not help:** it says why, as far as the server knows. More is in the kernel's messages: `journalctl -k | grep innkeeper-quota`.
- **"The kernel … cannot limit disk space":** the package with its module could not be installed, for example without a connection. The agent tries again every ten minutes. By hand: `sudo apt install linux-modules-extra-<version>`.
- **To see what the kernel holds a project to:** as root, `df -h /home/<project>` shows its limit as the size.
- **To see the state on the server:** `findmnt -no OPTIONS /` shows `prjquota` on XFS. On ext4, `sudo tune2fs -l <disk> | grep features` shows `quota`.
