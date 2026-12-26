# Disk limits

With disk limits on, the server's kernel holds each project to its disk space: its home, and its containers with their images and volumes. Without them, one project can fill the disk. Then the databases stop, and with them every site and the panel. The decisions behind this are in [ADR-0031](../adr/0031-disk-quotas.md).

**Console → Servers → the server → Disk limits.** Those who may [manage servers](staff-and-roles.md) can change it, with their passkey.

## Turn them on

It takes **a restart of the server**, as its disk has to be prepared before it is in use. That is easiest while the server is still new.

1. Press **Turn disk limits on**. The server gets ready, which takes up to two minutes. Nothing else changes yet.
2. Press **Restart the server…** when it suits you. The sites and apps are away until it is back, usually for about a minute, and so is the panel if it runs there. The page goes on by itself. You can also restart the server later, or at your provider.
3. The card says **On**.

**Turn disk limits off** works the same way.

## Where it works

| | |
|---|---|
| File systems | ext4 and XFS. That is what the images of nearly all providers have |
| Homes on a disk of their own, at `/home` | Yes, if the disk is in `/etc/fstab` |
| Servers that are containers, such as LXC or OpenVZ | No: their kernel and disk belong to the machine they run on |
| ext4 made with inodes of 128 bytes, as on disks from before 2008 | No |

The card says why, if a server cannot have them.

## What it does on the server

| The homes are on | What the agent does |
|---|---|
| XFS, as the system's own disk | Adds `rootflags=prjquota` to the kernel's command line: with `grubby` on AlmaLinux, and in `/etc/default/grub.d/90-innkeeper-quota.cfg` on Ubuntu |
| XFS on a disk of their own | Adds `prjquota` to its line in `/etc/fstab` |
| ext4, as the system's own disk | Puts a small script into the initramfs, which runs before the disk is opened. On Ubuntu: `/etc/initramfs-tools/scripts/local-premount/innkeeper-quota`. On AlmaLinux: `/usr/lib/dracut/modules.d/95innkeeper-quota` |
| ext4 on a disk of their own | Has the service `innkeeper-quota.service` run the same script before the disk is mounted |

**The script for ext4 makes the disk fit the kernel, at every start.** ext4 needs the kernel's module `quota_v2` for this. Ubuntu's kernel for virtual servers comes without it, so the agent installs the package `linux-modules-extra` for each kernel, also after updates. A kernel without the module could not write to a disk with quotas. If such a kernel starts anyway, the script turns the quotas off, and the server works as usual, without limits. The card says so. After a start with a kernel that has the module, they are on again.

## If something is wrong

- **The card says that a restart did not help:** it says why, as far as the server knows. More is in the kernel's messages: `journalctl -k | grep innkeeper-quota`.
- **"The kernel … cannot limit disk space":** the package with its module could not be installed, for example without a connection. The agent tries again every ten minutes. By hand: `sudo apt install linux-modules-extra-<version>`.
- **To see the state on the server:** `findmnt -no OPTIONS /` shows `prjquota` on XFS. On ext4, `sudo tune2fs -l <disk> | grep features` shows `quota`.
