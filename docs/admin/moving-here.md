# Move accounts here from cPanel

An account of cPanel becomes a project: its websites, mail, databases, scheduled jobs, SSH keys, FTP logins, certificates and DNS. The old server does not notice, and goes on working until you change the DNS. The design is in [ADR-0060](../adr/0060-an-account-becomes-a-project.md), and for mail in [ADR-0061](../adr/0061-its-mail.md).

**For a whole server**, let Innkeeper [fetch its accounts by itself](moving-a-server.md), and what changes there meanwhile, too. This guide is for a single account from its archive. What becomes of each part is the same.

**Your customers can do it, too**, without you: see [below](#8-customers-bring-their-sites-themselves).

> **This is new.** Nobody has moved a real account with it yet, only [made-up ones](../testing.md). Look at each site before it goes live. And please send us [a report of the form of your archives](cpanel-form.md), which names nobody: it shows us what we have not thought of.

You need the role owner or administrator on the [staff](staff-and-roles.md).

## 1. Get the archive

On the old server, as root:

```bash
/scripts/pkgacct anna
```

This writes `cpmove-anna.tar.gz`, usually in `/home`. A full backup that somebody made in cPanel, under **Backup**, works too, also in parts.

Then copy it into the folder for archives of the new server, as root there:

```bash
scp root@old.example.com:/home/cpmove-anna.tar.gz /var/lib/innkeeper/agent/arrivals/
```

Only root can look into this folder. An archive has everything of an account, passwords included, so [delete it](#7-tidy-up) when you no longer need it. Innkeeper reads it with a program of its own that sees this one archive and nothing else of the server: `innkeeper-archive-<random>.service`.

## 2. Look into it

Open **Moves** in the console. It lists the archives on each server. Choose **Look into it**. This changes nothing. Large archives take some minutes.

Then you see a list of everything that is in the account, with one of four words. Once the project is here, the list folds up at the end of the page.

| Word | What it means |
|---|---|
| **Comes along** | It is here as it was |
| **Changes** | It comes along, and the list says what changes. A site with PHP 8.0 gets 8.1, for example |
| **Stays behind** | It does not come along. The list says why, and what you can do instead |
| **Decide** | You have to say something first. Another project has the domain already, for example, or the plan is too small |

What you have to decide is on the lamp, at the top. Choose the project's name, its customer, its plan, and the time zone of its jobs. The list follows what you choose. With **Leave it out**, a domain stays behind. Its files come along all the same.

**Keep the account's name if you can.** The names of databases and of their users begin with it, and they stand in the settings of the sites. With another name, `anna_shop` becomes `bakery_shop`, and Innkeeper writes that into the settings: into each file where it finds a database user with its password. Names that do not begin with the account's stay as they are in the files, as they could mean something else there. The list says of each what happens.

## 3. Move it

Choose **Move anna here**. Innkeeper makes the project, and its server fills it. You can close the page. Meanwhile, nobody can change the project.

**If it breaks off**, the page says why. Choose **Try it again**, and the server empties the project and begins anew. Or **Give it up**: that removes the project, and the archive stays.

## 4. Read what came of it

**What came of it** says how many files came along, and what you have to look at:

- **Databases** with fewer tables than the archive has, or with statements that failed. The first of them are shown.
- **Users of databases with a new password.** MySQL 8 keeps passwords in a way that MariaDB does not know. Innkeeper looks for each password in the settings of the sites, and tests what it finds. If none fits, the user gets a new password, and the report names the files where the old one probably stands. Set a password on the project's page, under **Databases**, and enter it there.
- **Names to change in the settings of the sites**, if the project has another name than the account, and no file with settings was found that has them.
- **Mailboxes** that did not get all their messages, and why.
- **What was left out** of the files. That is mostly cPanel's own: logs, caches and its settings.

**Save as a text** gives you the report with the whole list, such as for the customer.

**Innkeeper compares the sites**, too, with those on the old server, as long as they still are at the address that is in the archive. The page says for each whether it is the same, different, or [worse here](moving-a-server.md#4-look-at-them).

## 5. Go live

Until now, the sites are closed to visitors, and the jobs do not run. So a newsletter does not go out twice, once from each server.

1. Open the project. Each site has a link on its card that opens it for you alone. Look at some pages, and sign in once.
2. On the page of the move, choose **Go live**. The sites open, and the jobs run.
3. On the old server, stop the jobs of the account. Otherwise they run in both places.
4. [Change the DNS](domains.md) of its domains. If your name servers are set up here, the zone is here already, with the records that somebody made: change the name servers at the registrar. Otherwise change the addresses of the websites where the DNS is now.

HTTPS works at once, as the certificates came along. A site gets its own a week before they end.

**Mail comes here once the DNS leads here.** Before, look into a mailbox with a mail program or webmail: the messages and the old password should be there. **What comes to the old server after you made the archive is not in it.** So make the archive shortly before the change, and look into the old mailboxes some days later: other servers go by the old DNS for a while. For a mailbox whose password you know, Innkeeper [fetches them](mail.md#mail-from-another-server).

**What visitors enter in between is not copied.** An order in a shop that somebody placed on the old server after you made the archive is only there. So move shops at a quiet hour, and close them on the old server first. From [a server that still runs](moving-a-server.md), Innkeeper fetches what is new until you go live.

## 6. Its mail

What becomes of it:

| | |
|---|---|
| **Mailboxes** | All messages in all folders, with their marks and dates. Mail programs know them again, and do not load everything anew |
| **Their size** | As it was. If there was no limit: twice what is in it, and 1 GB at least |
| **Passwords** | The old ones go on working. In the mailbox's list, such a password is called *From the old server*, with the day on which it was last used. Once everybody has a new one, take it back. A few cannot be taken over, and the list says which |
| **Forwarders** | They become [addresses that lead to others](mail.md#addresses-that-lead-to-others). If there is a mailbox of that name, it keeps its mail, and copies go on. **Those that lead to a program or a file stay behind** |
| **All other addresses** | They lead where they led, or are refused |
| **The account's own mailbox** | It collected what the server sent to the account, and often all mail to addresses that do not exist. If there is something in it, it becomes `anna@example.com`, without a password |
| **Automatic answers** | They become a rule of the mailbox, with the same first and last day. Everybody gets the answer once in three days |
| **Rules that sort mail** | They stay behind. Make them again in [webmail](mail.md) |
| **The key that signs mail** (DKIM) | It comes along, so that signatures fit whatever the DNS says |
| **A domain whose mail is elsewhere** | Its MX record leads to Google or Microsoft, for example. Then its mailboxes stay behind, as nothing comes there any more. Look whether somebody still needs what is in them |

If your server takes [no mail](mail.md), the list says so, and all of it stays where it is, with its DNS records.

**What arrives at the old server after you made the archive** is fetched from there. In the project, under **Email**, open each mailbox, choose [**Bring its mail from another provider**](mail.md#mail-from-another-server), and enter its old password, before the DNS changes or after that. Each mailbox becomes what the old one is by then, as long as nobody has used it here.

The settings of mail programs change only if they have the name of the old server. `mail.example.com` goes on working once the DNS leads here.

## 7. Tidy up

On **Moves**, choose **Delete** beside the archive. The project stays. Keep the account on the old server for some weeks, until you are sure.

## 8. Customers bring their sites themselves

Whoever orders hosting has a website somewhere else, more often than not. cPanel lets every customer make a full backup of their own account. So they can bring it here on a Sunday evening, and nobody of you has to do anything ([ADR-0066](../adr/0066-bringing-ones-own-site.md)).

**What they do**: they open their empty project, and choose **I have a site elsewhere**. The page says how to get the backup out of cPanel. They upload it, read what comes along, and choose **Bring it here**. Then they look at their sites, and **Go live** themselves. After that, the page says for each domain what to change: your name servers, if the domain's records are here, or each record with its old and new value.

In [the shop](shop.md#what-people-see), they can say so when they order: **With the website that I have**.

| | |
|---|---|
| **Into which project** | One that is empty: no databases, no mail, no apps, no jobs, no FTP accounts, and one site at most, which gives way. All else is named on the page. It stays the same project, with its name and its plan |
| **How much** | What their plan has room for. If the account has more, the list says so, and they can leave domains out or ask you. A file can have as much as the plan has in space, and 50 GB at most. A tenth of the server's disk stays free, whatever comes |
| **Names of databases** | They change with the project's name, and Innkeeper writes them into the settings of the sites, as for [your own moves](#2-look-into-it) |
| **Domains** | They count as if the customer had entered them. One that somebody else here has does not come. The customer reads that somebody has it, and not who |
| **How often** | One backup at a time for each customer, and five in a day |
| **When many come at once** | A server fills one project of a customer at a time. Your own moves go first |
| **If the line breaks** | They choose the same file again, and it goes on from there |
| **If they think again** | **Give it up** empties the project, and it is as it was. The old host does not notice any of it |
| **The backup** | It has passwords in it. So it is deleted seven days after going live, or 14 days after the upload if nothing came of it. They can delete it at once |

**What you see**: *Moves* has what customers bring, with *brought by its customer*. Open one to read its list and how far it is. You can give it up for them, such as if they ask you to. What becomes of it otherwise is theirs to say.

**If you would rather do it yourself**, turn it off under **Settings → Customers bring their own sites**. The page then sends them to you.

## What to know

| | |
|---|---|
| **Paths** | Files keep their places in the home: `public_html` stays `public_html`. If the home was elsewhere, such as in `/home2`, the project finds it at the old path, too |
| **PHP** | 7.4 and 8.1 to 8.6 are here. Older versions become 7.4, and 8.0 becomes 8.1. **There is no PHP 5**, and a site that needs it will probably not work |
| **`.htaccess`** | It works as before. Lines that are cPanel's own do nothing. If the path of the home changes, it is changed in these files |
| **Redirects to `www.`** | Names with and without `www.` both lead to the site. If its program redirects from one to the other, it goes on doing so |
| **Databases** | From MySQL and MariaDB to MariaDB. For PostgreSQL, the users are not in the archive: make new ones |
| **Connections from outside** | Databases take none. Use a [tunnel over SSH](ssh-and-files.md) |
| **Jobs** | Commands with cPanel's paths of PHP are changed. What a job prints is in its journal, and is not sent by email |
| **SSH keys** | They come along, but for those that may only do some things, as keys here cannot say that |
| **FTP logins** | They become [FTP accounts](ftp.md) with their folders, also the account's own. Passwords come along if the old server kept them as SHA-512, SHA-256 or bcrypt. A login of a domain that stays behind gets the project's name, such as `web@anna`. **FTP has to be on**: the list says so if it is off. Programs need the new server's name, or one that leads to it |
| **A suspended account** | becomes a [suspended](suspending.md) project. Passwords of its mailboxes and FTP accounts come along. Those of its databases do not: cPanel changes them for as long as the account is suspended, says its documentation. So let the account go on there before you make the archive, if its customer may come back |
| **Old messages in another form** | A few servers keep mail as *mdbox*. Then the mailboxes come empty. [Fetch their mail](mail.md#mail-from-another-server) from the old server |
| **Calendars, contacts and mailing lists** | There are none here. Save them in cPanel first |
| **Resellers** | Their account comes along as one project. Their customers' accounts have archives of their own, or come [from the server](moving-a-server.md) |

## When something does not work

- **"There is a project of this name already."** Choose another name, or remove the other project. After you gave a move up, its name is free again as soon as the server has removed it, within a minute.
- **"This archive cannot be taken."** Either it is not of cPanel, or it is damaged, or something in it would write outside its own folder. cPanel never does that. Make it again. [`ik cpmove inspect`](cpanel-archives.md) says more about it.
- **A site shows an error.** Look at its [logs](apache-and-php.md). Often it is an older version of PHP, or a database user with a new password.
