# Bring the accounts of a running cPanel server here

You have a server with cPanel, with a dozen or some hundred accounts, and want them all here. Innkeeper connects to it, brings the accounts one after the other, and fetches what has changed as often as you like. Then it switches them over, at night if you like: a visitor reads *One moment* for a minute or two, and nobody loses an order or an email. The design is in [ADR-0063](../adr/0063-from-a-running-server.md) and [ADR-0064](../adr/0064-the-switch.md).

**All of your business comes here, with WHMCS?** Then begin with [the guide for the whole way](moving-your-business.md), which says when each step is due.

For a single account, or if you only have a backup, [an archive](moving-here.md) is enough. That guide also says what becomes of each part of an account. It is the same here.

> **This is new.** Nobody has moved a real server with it yet, only [a made-up one](../testing.md). Begin with one or two accounts that you know, and look at them before you bring the rest. And please send us [a report of the form of your archives](cpanel-form.md), which names nobody.

## What you need

- The role owner or administrator on the [staff](staff-and-roles.md).
- The **root user** of the old server, over SSH.
- On the old server, OpenSSH 7.2 or newer and `rsync`. Every system on which cPanel still runs has both.
- On the old server, **2 GB free** where the homes are. An account is packed there without its files and mail, and that is deleted at once.
- Here, room for all accounts. The console says how much there is.

## 1. Connect the old server

1. In the console, open **Moves**, and choose **Connect an old server…**. Enter the old server's name or address, and the port of SSH.
2. The console shows a line that begins with `restrict`. Sign in on the old server as root, and add this line at the end of `/root/.ssh/authorized_keys`.
3. The console shows a **fingerprint**, and a command. Run the command on the old server. If it prints the same fingerprint, choose **It is the same: go on**. If not, somebody else answers in its place: do not go on.

The key was made on your new server for this one old server, and never leaves it. It works from your new server's address only, unless Innkeeper does not know which address the old one sees. Then the line has no `from=`.

Now Innkeeper asks for the accounts. With hundreds of them, that takes some minutes.

## 2. Say what the packages become

As long as a package has no plan, that is on the lamp of the old server's page. Choose one of your [plans](plans.md) for each, or let Innkeeper make them, with **Make a plan for …** or **Make … plans**: such a plan has the package's space, sites, domains, mailboxes and databases. cPanel knows no limits for memory and processors, so a plan that is made here gets the usual ones. Change them under **Products and plans**.

Later, **Packages become plans → Show them…** lists all of them, at the end of the page.

## 3. Choose accounts, and bring them

At the top of the page stands how many accounts are where on their way: **Still to come**, **On their way**, **Here, not compared**, **Ready to switch over** and **Live here**, and those that **Need you**. The same words above the list show only these. **Find an account** looks for a name, a domain or a package. Each account has one sentence that says where it is. Those that need you come first.

The list says of each account what will make trouble:

- **To decide**: a project here has the name or a domain already. Such an account waits for you before anything is made.
- **Good to know**: it uses a version of PHP that is not here, for example, it is a reseller, or it is [suspended](#suspended-accounts).

**Bring all …** brings everybody who is still to come. Or choose some, and then **Bring … here**. They wait in a queue. Two at a time are packed, become projects, and get their databases, files and mail, all by themselves. You can close the page.

**If something has to be decided about an account, it waits among those that *need you*, and the next one goes on.** Open it with **Look at it**. What you have to decide is on the lamp. Decide as you would [with an archive](moving-here.md#2-look-into-it).

Under **How they come**, at the end of the page, you set:

| | |
|---|---|
| **How many at once, and how fast** | 1 to 5 accounts, for bringing them and for switching them over. More of them make more work for the old server. The speed is in megabytes a second, for all of them together. Without a number, it is as fast as it goes |
| **Whether anything begins** | With **Pause**, what is under way ends, and nothing new begins |
| **Each night** | Between 1 and 5 o'clock, what has changed there is fetched for all projects from there that are not live yet |

What Innkeeper runs on the old server has the lowest priority, so its sites go first.

## 4. Look at them

**The page of an account shows its way in five steps**: looked at, chosen, here, compared, switched over. What needs you is on the lamp, and what becomes of it stands beside: its project, its customer, its plan, and what was left out.

All projects are closed to visitors, and their jobs stopped. Each site has a link on its card that opens it for you alone. **What came of it** says what you should look at, as [with an archive](moving-here.md#4-read-what-came-of-it).

**Innkeeper compares them, too**, once each account is here, and whenever you choose **Compare**. It opens the first page of each site and up to ten that it links to, on both servers, and counts the messages in each mailbox. Each site gets a word:

| | |
|---|---|
| **The same** | Pages say the same, and nothing is missing. Numbers in them may differ |
| **Different** | Some text or a title is another one. News, prices and counters change all the time, so look for yourself. **Fetch what has changed** often settles it: they are compared again once it is here |
| **Worse here** | A page shows an error, a message of PHP or much less text than there, or pictures, styles or scripts are missing. Mend that before visitors come. If it is as it should be, choose **It is good enough** |
| **Not there either** | The old server does not show the page, so there is nothing to compare |

Open a page in the list to see both sides next to each other. Those with something that is worse here are among those that *need you*.

Nothing is changed for this. Innkeeper only reads, as a visitor does, and leaves out links that sign out, buy or delete something. What is behind a sign-in or a form, it does not see: try your customers' most important shops yourself.

## 5. Fetch what has changed

Choose accounts, and then **Fetch what has changed**. Or let it happen each night. It takes minutes where the first time took hours, as only what is new comes.

- **Files and databases become what they are over there.** What somebody changed in them here is lost. So do not work on a site here before it is live.
- **Mailboxes get what is new.** Nothing is taken out of them.
- **What was made there meanwhile is made here, too**: sites, domains, databases, mailboxes, addresses, jobs, SSH keys, FTP accounts and DNS records. So are new passwords. The page of the move lists it under **What has changed there since**.
- **What you removed or changed here stays so**, such as a mailbox that nobody needs, or an address that leads elsewhere now.
- **What was removed there stays here.** The page says so. Look at SSH keys and FTP accounts above all: here, they still let somebody in.
- **What cannot come is said with the reason**, and tried again the next time.

## 6. Switch over

Now the visitors come. A switch takes an account's visitors, mail and DNS from the old server to its project here, and nothing that somebody writes meanwhile is lost ([ADR-0064](../adr/0064-the-switch.md)). Begin with one account that you know. Then do the others, a few at a time or all in one night.

### What happens

1. What has changed is fetched, while the old sites go on.
2. **The old sites show *One moment***, usually for a minute or two. The old jobs stop.
3. The last copy is made, and the sites here have to answer.
4. **The project opens here.** From now on, only what people do here counts.
5. The old server leads whoever still comes there on to here: visitors and mail both.
6. The DNS records on the old server that led there lead here. All others stay as they are, and so do those for cPanel's own pages.

**If something does not work before the project is open, the old sites go on by themselves**, with their jobs. The page says why. Nothing is deleted on the old server, ever.

### A day before: Get ready

On the page of an account, **Show what changes in its DNS** lists each record that would change, and changes nothing.

**Get ready** has others remember these records for five minutes only, instead of hours. The page says by when everybody has noticed. You can leave it out: the old server leads everybody here, however long they remember its address.

### Switch over

On the page of an account, choose **Switch … over**. For many, choose them in the list of the old server, and then **Switch … over**. The button at the top of that page is for all that are *ready*: here, compared, and not worse. Each asks when:

- **Now**. You see each step.
- **At a time**, such as at night. You get an email about what became of it.

As many go at once as [accounts are fetched at once](#3-choose-accounts-and-bring-them), and each takes about a minute if little has changed. With five at once, two hundred accounts take some forty minutes. **After three in a row that did not work, the others wait for you**, as something is wrong with more than one account then.

An account stays as it is if something is in the way, such as a site that is worse here than there. The page says what. Look at it, and accept it if it is all right.

### Suspended accounts

They come as [suspended](suspending.md) projects. You find them among those that are *Here, not compared*, as there is nothing to compare, and not among those that are *ready*. Choose them in the list, and switch them over with the others. Their customers may pay one day, when the old server is long gone.

- **They are not compared**: their sites are closed here, and on the old server too.
- **After the switch**, their visitors read here that the site is not available. The old server does not lead them here, as cPanel shows its own page first. That does not matter as long as the account is suspended. If the DNS is somewhere else, it has to be changed before the project goes on. The letter waits until then.
- **Their databases have other passwords.** cPanel changes them when it suspends an account, says its documentation, and so nobody can tell us the ones that the site knows. If you think that a customer comes back, let the account go on over there, and choose **Fetch what has changed** before the switch. Then the right ones come along. Otherwise give the database's user a new password once the project goes on, and enter it in the site's settings.

### Afterwards

The page of the account says for how long visitors read *One moment*, when the last one came by way of the old server, and where each domain leads.

**If the DNS of a domain is with somebody else, only its owner can change it.** Nobody has to hurry, as the old server leads everybody here. But it has to be done before you switch that server off. Choose **Read the letter**: it says which records are in the DNS now, and what they shall be, in English or German. Change it as you like, and send it, or copy it if the project has no customer. If something still leads to the old server a week later, a second letter goes out by itself.

**Domains with the old server's name servers** need others before it is gone:

- **The names are your own**, such as `ns1.host.example`: once all domains are here, give these names the address of this server where your own domain is registered. All of them follow at once, and no customer has to do anything. For that, [the name servers here](domains.md) have to be set up before the accounts come.
- **They are not**: each customer has to enter others. The letter says which.

If you sold the accounts in WHMCS, it can go on selling them, and nobody has to order anew: [give them to it](whmcs.md#accounts-that-came-from-cpanel). Do that before you end anything there.

### Go back

**Go back** has the old server serve an account again: its sites, jobs, mail and DNS records are what they were at the switch. The project here closes. It works for as long as the old account is there. For up to five minutes, some visitors still come here, and read that the site is closed.

**What was written here since stays here, and the old server does not get it.** Innkeeper says before which files, databases and mailboxes that is. An order that was taken here has to be entered over there by hand.

If you switch over again later, it asks before it overwrites these things.

### Or go live by hand

If you would rather change the DNS yourself, choose **Go live** instead. The sites open here, the jobs run, and nothing changes on the old server. The rest is as [with an archive](moving-here.md#5-go-live): stop the jobs over there, and change the DNS.

**From then on, or from the switch on, no file and no database is fetched for this project any more.** Otherwise the old server would overwrite what its customers do here.

## 7. Switch the old server off

On the old server's page, **Who still needs this server** stands below the accounts, and above them once nobody does. It counts:

- accounts that are not live here,
- domains whose site or mail still leads there, with a button that writes to the customers who have not been told yet,
- domains that have its name servers.

When it says **Nobody, as far as Innkeeper can see**, wait some days more. Then look for what is on it besides accounts, such as your own website, a WHMCS, backups, or a program of yours. Innkeeper does not know about these.

Then choose **More → Forget this server…**. The key is deleted, and projects stay as they are. Take the line out of `/root/.ssh/authorized_keys` on the old server, too.

> **Do not forget it too early.** The old server goes on leading visitors here without us. But Innkeeper cannot go back to it any more, and no longer looks where the domains lead.

Keep the old server, or a backup of it, for some weeks after that.

### Tell us how it went

Nobody of us has cPanel, so what we know of real servers, we know from hosts who tell us. With **More → How it went, without names…**, the page of the old server writes a short text for that: how many accounts came, which sites are the same, how long it took, and which sentences Innkeeper said, and how often. Wherever a sentence had a name in it, there is a gap.

It has no names, no domains, no addresses, and nothing that anybody wrote. **Innkeeper sends it nowhere.** Read it, take out what you do not want to tell, and send it to the person who asked you for it. Write the report before you forget the old server, as it goes with it.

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
| `whmapi1 mass_edit_dns_zone` | One record at a time, if it leads to the old server. **Get ready** uses it, too |
| `mkdir`, `tee`, `mv`, `rm` | The file `innkeeper.conf` in `/etc/apache2/conf.d/userdata/std/2_4/ACCOUNT/` and in `ssl/2_4/ACCOUNT/`. It shows *One moment* to visitors, or leads them on |
| `/usr/local/cpanel/scripts/rebuildhttpdconf`, `restartsrv_httpd --graceful` | The web server reads it. Requests that are under way end as usual |
| `crontab -u ACCOUNT` | Each line gets `#innkeeper#` before it, so that no job runs on both servers |
| `whmapi1 set_service_proxy_backends`, `set_manual_mx_redirects` | cPanel leads the account's visitors and mail on to the new server. The functions with `unset` before their names end that |
| `exim -bt`, `date`, `whmapi1 listaccts` | Where a mail would go, what time it is there, and whether the account is suspended. This only reads |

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
| **Switch did not work** | The old site goes on as it was, and the page says why. Often a site here has an error: a program that is tied to the old server, for example. Mend it here, or on the old server and fetch again. Then switch over again |
| **Not led on** | The project is open here, but the old server does not lead visitors on: its sites show *One moment*. Records are changed all the same. Choose **Try that again**, or **Go back** |
| **The old site is back by itself** | Its pause ended, as our server could not reach it for ten minutes. Nothing was opened here. Switch over again |
| **A job does not run on the old server after going back** | Look for `#innkeeper#` in the account's crontab there, and take it out |
| **It broke off** | Choose **Try it again** on the page of the move. Files that are here already do not come again |

After [Innkeeper itself came back from a backup](recovery.md), nothing is fetched into projects that were here by then: the backup may not know that one of them is live since.
