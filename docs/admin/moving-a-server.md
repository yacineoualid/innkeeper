# Bring the accounts of a running cPanel server here

You have a server with cPanel, with a dozen or some hundred accounts, and want them all here. Innkeeper connects to it, brings the accounts one after the other, and fetches what has changed as often as you like, until the day on which you switch over. Meanwhile the old server goes on, and its customers notice nothing. The design is in [ADR-0063](../adr/0063-from-a-running-server.md).

For a single account, or if you only have a backup, [an archive](moving-here.md) is enough. That guide also says what becomes of each part of an account. It is the same here.

> **This is new.** Nobody has moved a real server with it yet, only [a made-up one](../testing.md). Begin with one or two accounts that you know, and look at them before you bring the rest. And please send us [a report of the form of your archives](cpanel-form.md), which names nobody.

## What you need

- The role owner or administrator on the [staff](staff-and-roles.md).
- The **root user** of the old server, over SSH.
- On the old server, OpenSSH 7.2 or newer and `rsync`. Every system on which cPanel still runs has both.
- On the old server, **2 GB free** where the homes are. An account is packed there without its files and mail, and that is deleted at once.
- Here, room for all accounts. The console says how much there is.

## 1. Connect the old server

1. In the console, open **Moves**, and choose **Connect**. Enter the old server's name or address, and the port of SSH.
2. The console shows a line that begins with `restrict`. Sign in on the old server as root, and add this line at the end of `/root/.ssh/authorized_keys`.
3. The console shows a **fingerprint**, and a command. Run the command on the old server. If it prints the same fingerprint, choose **It is the same: go on**. If not, somebody else answers in its place: do not go on.

The key was made on your new server for this one old server, and never leaves it. It works from your new server's address only, unless Innkeeper does not know which address the old one sees. Then the line has no `from=`.

Now Innkeeper asks for the accounts. With hundreds of them, that takes some minutes.

## 2. Say what the packages become

**Packages become plans** lists each package that is in use. Choose one of your [plans](plans.md) for each, or let Innkeeper make them: such a plan has the package's space, sites, domains, mailboxes and databases. cPanel knows no limits for memory and processors, so a plan that is made here gets the usual ones. Change them under **Plans**.

## 3. Choose accounts, and bring them

The list says of each account what will make trouble:

- **To decide**: a project here has the name or a domain already. Such an account waits for you before anything is made.
- **Good to know**: it uses a version of PHP that is not here, for example, or it is a reseller.

Choose accounts, and then **Bring … here**. They wait in a queue. Two at a time are packed, become projects, and get their databases, files and mail, all by themselves. You can close the page.

**If something has to be decided about an account, it waits with *Waits for you*, and the next one goes on.** Open it with **Show it**, and decide as you would [with an archive](moving-here.md#2-look-into-it).

Under **How they come**, you set:

| | |
|---|---|
| **Accounts at once** | 1 to 5. More of them make more work for the old server |
| **Speed** | In megabytes a second, for all of them together. Without a number, it is as fast as it goes |
| **Pause** | What is under way ends, and nothing new begins |
| **Fetch what has changed each night** | Between 1 and 5 o'clock, for all projects from there that are not live yet |

What Innkeeper runs on the old server has the lowest priority, so its sites go first.

## 4. Look at them

All projects are closed to visitors, and their jobs stopped. Each site has a link on its card that opens it for you alone. **What came of it** says what you should look at, as [with an archive](moving-here.md#4-read-what-came-of-it).

**Innkeeper compares them, too**, once each account is here, and whenever you choose **Compare**. It opens the first page of each site and up to ten that it links to, on both servers, and counts the messages in each mailbox. Each site gets a word:

| | |
|---|---|
| **The same** | Pages say the same, and nothing is missing. Numbers in them may differ |
| **Different** | Some text or a title is another one. News, prices and counters change all the time, so look for yourself. **Fetch what has changed** often settles it |
| **Worse here** | A page shows an error, a message of PHP or much less text than there, or pictures, styles or scripts are missing. Mend that before visitors come. If it is as it should be, choose **It is all right** |
| **Not there either** | The old server does not show the page, so there is nothing to compare |

Open a page in the list to see both sides next to each other. In the list of accounts, **Show: Worse here** finds what is left to do.

Nothing is changed for this. Innkeeper only reads, as a visitor does, and leaves out links that sign out, buy or delete something. What is behind a sign-in or a form, it does not see: try your customers' most important shops yourself.

## 5. Fetch what has changed

Choose accounts, and then **Fetch what has changed**. Or let it happen each night. It takes minutes where the first time took hours, as only what is new comes.

- **Files and databases become what they are over there.** What somebody changed in them here is lost. So do not work on a site here before it is live.
- **Mailboxes get what is new.** Nothing is taken out of them.
- **What was made there meanwhile is made here, too**: sites, domains, databases, mailboxes, addresses, jobs, SSH keys, FTP accounts and DNS records. So are new passwords. The page of the move lists it under **What has changed there since**.
- **What you removed or changed here stays so**, such as a mailbox that nobody needs, or an address that leads elsewhere now.
- **What was removed there stays here.** The page says so. Look at SSH keys and FTP accounts above all: here, they still let somebody in.
- **What cannot come is said with the reason**, and tried again the next time.

## 6. Go live, one by one

On the page of a move, choose **Fetch what has changed** a last time, and then **Go live**. The rest is as [with an archive](moving-here.md#5-go-live): stop the jobs on the old server, and change the DNS.

**From then on, no file and no database is fetched for this project any more.** Otherwise the old server would overwrite what its customers do here.

## 7. Forget the old server

When all accounts are here, choose **Forget this server**. The key is deleted. Projects stay as they are. Then take the line out of `/root/.ssh/authorized_keys` on the old server, too.

Keep the old server for some weeks, until you are sure.

## What Innkeeper does on the old server

Until you switch an account over, it reads. The only thing that it writes is a folder of its own beside the homes, which only root can look into, and it deletes that again. Nothing is installed. These are all commands:

| Command | What for |
|---|---|
| `whmapi1 listaccts`, `listpkgs`, `php_get_vhost_versions`, `get_domain_info` | The accounts, packages, versions of PHP and domains |
| `cat` | cPanel's version and that of the system, and the archive that `pkgacct` made |
| `getent passwd`, `df` | Where a home is, and how much space there is |
| `mktemp`, `find`, `rm` | The folder of its own |
| `pkgacct --skiphomedir` | An account without its files |
| `find`, `tar`, `rsync` | A home and its mail, and how many messages there are. They run **as the account's own user**, and not as root, so that no customer can lead them to files of others |

**When you switch an account over, it changes something**, and only then. All of it is for this one account, and can be undone:

| Command | What for |
|---|---|
| `whmapi1 listips`, `parse_dns_zone`, `hostname -f` | Which addresses and names the server has, and the records of the account's domains. This only reads |
| `whmapi1 mass_edit_dns_zone` | One record at a time, if it leads to the old server |
| `mkdir`, `tee`, `mv`, `rm` | The file `innkeeper.conf` in `/etc/apache2/conf.d/userdata/std/2_4/ACCOUNT/` and in `ssl/2_4/ACCOUNT/`. It shows *One moment* to visitors, or leads them on |
| `/usr/local/cpanel/scripts/rebuildhttpdconf`, `restartsrv_httpd --graceful` | The web server reads it. Requests that are under way end as usual |
| `crontab -u ACCOUNT` | Each line gets `#innkeeper#` before it, so that no job runs on both servers |
| `whmapi1 set_service_proxy_backends`, `set_manual_mx_redirects` | cPanel leads the account's visitors and mail on to the new server. The functions with `unset` before their names end that |
| `exim -bt`, `date` | Where a mail would go, and what time it is there. This only reads |

Each command is in the journal of the new server: `journalctl -u innkeeperd | grep "on an old server"`.

To [compare](#4-look-at-them) sites, it also asks the old web server for some of their pages. They are in the logs over there as `Innkeeper-Check`.

## When something does not work

| | |
|---|---|
| **Does not answer** | Look whether the server runs, and whether its firewall lets your new server in on this port. cPHulk and firewalls such as CSF may have locked it out: put its address on their list of trusted ones. Accounts that wait are tried again every five minutes |
| **Does not let us in** | The line is not in `/root/.ssh/authorized_keys`, or it was broken over two lines, or `PermitRootLogin` is `no` in `/etc/ssh/sshd_config`: `prohibit-password` is enough. Or the old server sees you with another address than the one behind `from=` |
| **Has another key** | Its SSH key was renewed, such as with a new system. Or somebody answers in its place. Choose **Compare its key again**, and compare the fingerprint as the first time |
| **No room here** | Make room, or take accounts out of the queue. Then choose **Let it go on** |
| **"…make 2 GB free…"** | The old server is nearly full. Innkeeper leaves 1 GB there free, whatever happens |
| **Files are missing** | The report counts files that the account's own user cannot read. Often root made them. Give them to the account on the old server with `chown`, and fetch again |
| **It broke off** | Choose **Try it again** on the page of the move. Files that are here already do not come again |

After [Innkeeper itself came back from a backup](recovery.md), nothing is fetched into projects that were here by then: the backup may not know that one of them is live since.
