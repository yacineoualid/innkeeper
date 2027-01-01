# Hosting accounts

A hosting account is a Linux user on a web server, with its own group, its own home directory and limits on CPU, memory, processes and [disk space](disk-limits.md). Everything the account runs stays inside those limits. Sites, apps, databases, [domains](domains.md), [mail](mail.md) and SSH access are added to it from the panel.

This guide covers creating, changing and removing accounts, and what each state on the **Hosting accounts** page means. The decisions behind it are in [ADR-0013](../adr/0013-desired-state-sync-and-hosting-accounts.md); the isolation model they build on is [ADR-0005](../adr/0005-account-isolation.md).

## Before you start

- You need at least one server with the **web** role. See [Servers](servers.md) to add one.
- The agent runs as root. The `innkeeper-agent` package's service already does.
- Limits are applied by systemd. On a server without systemd, such as a container, accounts are created but their limits are not applied, and they show as **Degraded**.

## Who can do what

| Role | See accounts | Create, change and remove accounts |
|---|---|---|
| Owner | yes | yes |
| System administrator | yes | yes |
| Billing, Support, Auditor | yes | |

Removing an account also asks for your passkey, if you have not used it in the last 10 minutes.

## Create an account

1. In the Admin console, open **Projects → Hosting accounts**.
2. Under **Create an account**, enter a **Name**. It becomes the Linux user name, so it must be 3 to 16 lowercase letters and digits, starting with a letter. Names that system users and services use, such as `root`, `admin`, `www`, `mail` or `mysql`, are refused. The name cannot be changed later.
3. Choose a **Server**, or leave **Let Innkeeper choose**. Innkeeper then picks an online web server first, then the one with the fewest accounts, then the one that joined first.
4. Set the **Limits**, or keep the defaults:

   | Limit | Default | Range | Meaning |
   |---|---|---|---|
   | CPU (percent) | 100 | 10 to 6400 | Percent of one processor core: 100 is one core, 250 is two and a half |
   | Memory (MiB) | 1024 | 128 to 262144 | The hard memory limit. Swap is not allowed |
   | Processes | 100 | 10 to 10000 | Processes and threads together |

   Where there are [plans](plans.md), choose the account's **Plan** instead, or **Limits of its own** to enter these.

   On a **personal server** (the setup profile), each account is one of your projects rather than a customer's, so the defaults are the whole server instead: 100 for each of its CPUs, all its memory and 10000 processes, within the ranges above. The form shows them for the server Innkeeper would choose. A server that has not reported its size yet gets the standard defaults.

5. Choose **Create account**. The account appears in the list as **Waiting** or **Applying**, and turns **Ready** within seconds if its server is online.

### Memory that is kept for the server

**All accounts together may use three quarters of the server's memory.** The rest, at least 1 GiB and at most 8 GiB, is for the databases, the web servers and Innkeeper; on a server with less than 2 GiB it is half. An account's own limit can be higher than that, and the limits of all accounts can add up to more than there is, as few use all they may.

If the accounts want more together, the kernel ends the largest of *their* programs. Without this limit, that could be MariaDB, and every site would be down with it. Whoever is signed in to the server over SSH counts with the accounts.

`systemctl show -P MemoryMax user.slice` shows the limit, in bytes. The agent sets it with the first account and takes it away with the last.

### What the server does

The agent on the account's server:

- creates a group and a user with the account's name and the same number as user and group ID. IDs come from the range 100000 to 199999 and are never used twice, even after an account is removed. Gaps in the numbers are normal: an attempt that was refused can use one up;
- gives the user the home directory `/home/<name>`, owned by the account, with mode `0750`, and the cage, `/usr/libexec/innkeeper/ik-cage`, as its login shell; puts it in the `innkeeper-accounts` group; and masks its systemd user manager. Only the keys added in the panel sign in as it ([SSH, files and the terminal](ssh-and-files.md));
- writes the limits to `/etc/systemd/system/user-<uid>.slice.d/50-innkeeper.conf`, then runs `systemctl daemon-reload`. The file sets `CPUQuota`, `MemoryMax`, `MemoryHigh` (90% of the hard limit, where the kernel starts to reclaim memory), `MemorySwapMax=0` and `TasksMax`, and the limits on the disk that has `/home` if there are any (`IOReadBandwidthMax`, `IOWriteBandwidthMax`, `IOReadIOPSMax`, `IOWriteIOPSMax`);
- writes the rules for what projects send to other servers to `/etc/innkeeper/outbound.nft`, and loads them now and at each start of the server, if any project has a limit on that ([plans](plans.md#what-a-project-sends-to-other-servers));
- limits all accounts together in `/etc/systemd/system/user.slice.d/50-innkeeper.conf` ([why](#memory-that-is-kept-for-the-server));
- checks every account again every 10 minutes and puts back what was changed by hand, such as the shell, the home directory's mode or the limits file.

The agent never takes over a user or group that already exists with another ID, nor an ID that another user or group holds. The account then shows as **Failed**, and nothing on the server is changed.

## The Hosting accounts page

With several accounts, the list has a search and shows only some if you want, and you can [do something to several at once](suspending.md#several-at-once).

Each account shows its user ID, its server, its home directory, its limits and its state. The page refreshes every 3 seconds while a change is on its way to a server, and every 15 seconds otherwise.

| State | Meaning |
|---|---|
| **Waiting** | Innkeeper is about to send the account to its server. |
| **Applying** | The server has not yet applied the latest change. A server that is offline applies it when it reconnects. |
| **Ready** | The server applied the latest change. |
| **Degraded** | The server applied the change in part. The message says what is missing. |
| **Failed** | The server could not apply the change. The message and its code say why. The server tries again every minute. |
| **Last backup** | The account is backed up a last time, and is removed once that is done. **Keep** calls it off. |
| **Removing** | The server is deleting the account. |
| **Being put back** | The account was removed and comes back from a backup. Until its data is there, its sites are closed and nothing of it runs. |
| **Data missing** | Its data could not all be put back. Open the project in the Customer panel to try again, or to let it run as it is. |
| **Suspended** | Somebody on the staff stopped it, and the list says why. See [Suspend a project](suspending.md). |
| **Server removed** | The account's server was removed from the installation. The account can no longer change. |

## Change the limits

Choose **Change limits** next to the account, enter the new limits, then **Save limits**. A limit on disk space needs a server with [disk limits](disk-limits.md) on. The account shows **Applying** until its server has written the new limits.

Where there are [plans](plans.md), the form has the account's plan with its exceptions, or all the limits of its own. That includes how many sites, domains, databases and apps it may have. A personal server has no plans, and limits only how much of the server a project may take: besides the four above, how fast it reads and writes the disk (**Disk speed**), and how fast its programs send to other servers (**Network speed**). Both are open until you enter a number.

## Remove an account

Choose **Remove** next to the account, choose what is to become of its [backups](backups.md#removing-a-project), then choose **Remove** with the account's name, and use your passkey if asked.

**Removing an account deletes its files, its databases and its container apps.** Unless you choose otherwise, it is backed up a last time first, and the account goes once that is done. If that backup fails, the account stays.

The server first stops everything the account runs: the services in its slice, then any process left that runs as its user. Then it deletes the limits file, the user with its home directory and every file in it, and the group.

The account shows **Removing** until its server confirms, then leaves the list. Its name can then be used again; its ID is not.

**Removed projects**, below the list, has the accounts whose backups are still kept: for 30 days, **Put it back** brings one back as it was ([how](backups.md#putting-a-removed-project-back)). Without a place for backups, or once they are deleted, nothing of it can be brought back.

## Servers that are offline or removed

- **Offline server.** Changes wait for it. When the agent reconnects, it gets every change it missed, in order. The agent keeps its last known accounts in `/var/lib/innkeeper/agent/desired.json` and keeps checking them while the control plane is out of reach.
- **Removed server.** Its accounts show **Server removed**, and nothing on the server is changed: the Linux users and their files stay there. Removing such an account only removes it from Innkeeper. Delete the users on the old server by hand, with `userdel --remove <name>`, if you need to.
- **A server that joins again** joins as a new server. Users left from before are not its accounts: creating an account with one of their names on it fails with `NameTaken` until the old user is deleted.

## Projects in the Customer panel

The **Customer panel** (`/panel`) shows the same accounts as **projects**: on a personal server, each project is a hosting account, so its sites and apps are isolated and limited like the account. Anyone whose role can see hosting accounts sees the projects; those who can manage them can create one there, by its name alone. It gets the [default limits](#create-an-account), which are the whole server on a personal server, or the [plan](plans.md) that they choose.

Each project has nine sections. Customers have them in [their menu](the-menu.md#for-your-customers), and you above the project's page. Each has an address of its own, and so has each site, so you can bookmark it or send it to a colleague, and the links in Innkeeper's emails lead to the right one:

| Section | What is there |
|---|---|
| **Overview**, or **Home** for customers | [The first page](first-pages.md): the sites, the room in the plan, what is kept and what happened lately. Behind it, what the project uses, and its server, user, home directory and limits |
| **Sites** | [Sites](#sites), each with [a page of its own](first-pages.md#a-sites-page): domains, logs, [WordPress](wordpress.md), and the [requests](monitoring.md#the-sites-of-a-project) it gets |
| **Domains** | The [DNS of your domains](domains.md), if it is here |
| **Email** | [Mailboxes and addresses](mail.md) under your domains |
| **Apps** | [All that runs](processes.md#the-page) besides the websites: apps, workers and jobs, and [apps in containers](container-apps.md). **Add an app** has [our list](app-catalogue.md), too |
| **Databases** | [Databases](databases.md), which site uses which, their users, phpMyAdmin and Adminer |
| **Files** | [Files](ssh-and-files.md#the-file-manager), and under **Other ways in** [the terminal and SSH keys](ssh-and-files.md), and [FTP](ftp.md) |
| **Backups** | [Backups](backups.md), and what was put back |
| **Security** | [What was looked at](advice.md#in-a-project), [harmful files](harmful-files.md), and what keeps others out of the sites |

What needs attention, such as a site that does not work, shows above them. An upload, an open terminal or a half-filled form goes on while you look at another section of the same project. Changing limits and removing a project stay in the Admin console for now.

### Sites

A project's **Sites** section holds its sites, and the way to [add another](adding-a-site.md). The name of one leads to [its page](first-pages.md#a-sites-page), where the rest of this is, under **How it is set up** ([ADR-0020](../adr/0020-sites-and-the-edge-routing-table.md)). A site runs **static files**, served by the edge, **PHP** ([ADR-0021](../adr/0021-php-sites.md)), or one of the project's [web apps](processes.md#serving-a-web-app) or [container apps](container-apps.md#domains-and-https).

- **Add a site**: [two questions](adding-a-site.md). Its name (3 to 32 lowercase letters, digits and hyphens, unique in the project) comes from its address, unless you enter another. **Also www.** adds `www.<domain>`, which redirects to it. A site's files go in `~/sites/<name>/public` in the project's home.
  - **Folder** is where the site's files are, from the project's home. Left empty, that is `sites/<name>/public`. Any other will do, such as `public_html`, also one inside the folder of another site. Letters, digits and `. _ - @ +` may be in it, and no part begins with a dot. You can change it later under **What it runs**: then visitors see the files of the other folder, and none are moved.
- **Domains**: the first domain is the site's primary domain; others can be added, each with its `www.` alias. A domain belongs to one site in the whole installation. The primary domain can be removed only once it is the site's last. With several customers, one cannot add a name [beside another's](customers.md#domains-beside-those-of-others).
- **DNS records**: each site lists the `A` and `AAAA` records to add at the domain's DNS provider, with the server's public addresses from setup. If the domain's DNS is [here](domains.md#records-of-sites), it has them by itself.
- **Check DNS** looks each domain up and says whether it points at this server: every address it resolves to must be one of the server's public addresses from setup. Otherwise it shows the addresses it found, or why the lookup failed. A domain that does not point here gets no certificate.
- **Preview**: each site has a preview address, `<site>-<project>.<server IPv4 with dashes>.sslip.io`, such as `blog-alice.203-0-113-10.sslip.io`, so it can be tried before its domains point here. sslip.io answers with the address written in the name. A server without a public IPv4 address in setup gets no preview. If you enter [a domain of yours](setup-and-settings.md#addresses-for-new-sites), new sites get a made-up name below it instead. Let's Encrypt limits the certificates for each registered domain per week, and sslip.io is not on the public suffix list, so its names may share that limit with sslip.io's other users: a preview's certificate can be refused for a while.
- **Certificates**: each domain shows its certificate's expiry date and issuer once the edge has one. The edge asks for it the first time someone opens the domain over HTTPS, and the panel shows it some seconds later. For a new site, the server itself is that someone, once the domain leads here.
- **Runs**: *Static files*, *PHP* or, if the project has one, *An app*, chosen when the site is made and changed later under **What it runs**. The files and domains stay the same.
  - **PHP version**: one per site. The versions that the PHP project still fixes are offered, newest first, with the default marked. Older versions (7.4 and 8.1 today) are offered for old sites only and marked *no security fixes*; the panel says since when.
  - **PHP settings**: the memory limit (32 to 4096 MiB), the upload size (1 to 2048 MiB, for both `upload_max_filesize` and `post_max_size`), the execution time (1 to 3600 seconds), and whether errors show in pages, for development only. Other settings go in a `.user.ini` file in the site's files.
  - **A PHP site that turns static** keeps its PHP version and settings for later. The edge serves no PHP source as a file (`.php`, `.phtml`, `.phar` and the like), so a `wp-config.php` stays private.
  - **The first PHP site** on a server makes the agent install Apache and PHP, and each version the first time a site uses it ([Apache and PHP](apache-and-php.md)). The site shows **One moment** meanwhile, which takes a few minutes.
  - **Apache serves PHP sites**, with `.htaccess` files, and hands their PHP to the project's own PHP-FPM, which runs as the project's user in its limits and sandbox, starting at the first request ([Apache and PHP](apache-and-php.md)). If installing or configuring fails, the site shows **Does not work**, with the error on its page (`WebStack`), and the agent tries again.
- **Remove the site…** takes it away and frees its domains; its files stay in the project's home. For 30 days, it is listed below the sites under **Removed in the last 30 days**. **Put back** brings it back as it was: its settings, domains, rules and path routes, and closed to visitors if it was. The page says what does not come back: a domain that another site has by now, and a path whose app is gone.

Each change goes to the project's server, where the agent makes the document root and gives the edge its routes. The site shows **One moment** until the server has done so, then **Ready**, and **Up** once it was asked. Or it shows **Does not work**, with the reason on its page, such as `EdgeNotRunning`. [What else it can say](first-pages.md#home). A new site's empty document root gets a placeholder `index.html` that says it is ready; upload the site's files over it. Removing a project removes its sites, and its databases and their users ([Databases](databases.md)).

On a server where the `innkeeper-web` group exists (it comes with the agent's package), home directories are `0710` with that group, instead of `0750` with the account's own group, so the web servers can reach the sites and nothing else (ADR-0017).

## Audit log and jobs

Creating an account, changing its plan or its limits (with the old and new values) and removing it are recorded in the audit log.

Each change is sent to its server by a background job, listed on the **Jobs** page as *Deliver hosting.account_changed to hosting-sync*. If an account stays **Waiting**, look there for a failed job.

## If something goes wrong

The code in brackets after the server's message says what happened.

| Code | Meaning and what to do |
|---|---|
| `OutboundLimits` | The rules for what projects send to other servers could not be loaded. The account works, and nothing limits what it sends. If nftables is missing, install the `nftables` package |
| `NoSystemd` | systemd is not running on the server, so the limits are not applied. The user, its home directory and the limits file are there. Use a server where systemd runs (not a container). |
| `NotRoot` | The agent does not run as root. Start it with the `innkeeperd` service from the package. |
| `NameTaken` | A user or group with this name already exists on the server, with another ID. Innkeeper does not take it over. Remove the account and choose another name, or delete the old user on the server if it is left over. |
| `IdTaken` | The account's ID is held by another user or group on the server, probably made by hand in Innkeeper's range. Remove the account and create it again, which gives it a new ID, or move the other user out of the range 100000 to 199999. |
| `SystemError` | A command such as `useradd` failed. The message holds its output. The server tries again every minute. |
| `SystemdReload` | `systemctl daemon-reload` failed. Check `systemctl status` and `journalctl -u innkeeperd` on the server. The server tries again every minute. |
| `SystemdStop` | While removing the account, systemd could not stop its slice (`user-<ID>.slice`). Check `systemctl status user-<ID>.slice` on the server. The server tries again every minute. |
| `ProcessesLeft` | While removing the account, some of its processes did not end within five seconds of being killed. The message lists them; look at them with `ps -o pid,stat,cmd -p <PID>` (a process stuck in the kernel shows `D`). The server tries again every minute. |
| `BadSpec`, `UnknownKind` | The agent did not understand the account. Upgrade the agent to the control plane's version. |

An account that stays **Applying** usually means that its server is offline: check the **Servers** page, then `systemctl status innkeeperd` and `journalctl -u innkeeperd` on the server.
