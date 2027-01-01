# Email

A project can have mailboxes under its own domains, such as `anna@example.com`, and addresses that lead to others.

## Before the first domain: the server

An administrator does this once. The first two decide whether others take your mail at all.

1. **The server has a name, and its address leads back to it.** In **Settings → This server's addresses**, the host name is such as `host1.example.com`, with an `A` record that leads to the server. At your hoster, set the *reverse DNS* (also *PTR* or *rDNS*) of the address to the same name. Big providers [ask for that](https://support.google.com/mail/answer/81126).
2. **Port 25 to others is open.** Many hosters close it on new servers and open it when asked. **Settings → The mail of your projects → Would it arrive?** says how both are. If yours stays closed, or the server's address has a bad name, use [a relay](#through-a-relay).
3. The server needs the roles *Mail in*, *Mailboxes* and *Mail out*. The first server has all roles unless you chose others at setup.

With the first domain, Innkeeper installs Postfix and Dovecot, gets a certificate for the server's name, and opens the ports 25, 465, 587, 993 and 995 in the [firewall](firewall.md). If your hoster has a firewall of its own, open them there too. If `ufw` or `firewalld` runs on the server, Innkeeper [leaves it alone](firewall.md), and the server's page has the command.

If another mail server runs on the machine, Innkeeper changes nothing and says so.

## The page

**Email** begins with all mailboxes of the project, and says how full each is and who reads it. Below them are the addresses that lead to others.

- **Click on a mailbox** and it opens beside the list, with all about it: its passwords, spam, who gets copies, mail from another provider, and its size. On a phone it is a page of its own. The address in the browser is that of the mailbox, so you can send it to a colleague.
- **Read it** opens it [in the browser](#webmail).
- Beside the list stands how the domain's mail does: whether it comes here, whether what you send is signed, and whether others could write in your name. **All about it** leads to the page of the domain, with its [records](#the-records), [who sends in its name](#who-sends-in-a-domains-name), the settings for mail programs, and what becomes of mail to addresses that nobody has. With several domains, each has its name above its mailboxes, which leads there.

## Move a domain's mail here

**The mailboxes first, then the records.** Until the domain's mail comes here, nothing changes for anybody: mail goes to where it is now, also what is sent from this server.

1. In the project, open **Email** and choose [**Add a mailbox**](#mailboxes). The domain gets its mail here with the first one. If it is to have only addresses that lead to others, choose **Add a domain** below the list.
2. **Add all mailboxes** that people use at the old provider, or [many from a list](#many-from-a-list), and the addresses that lead to others. What has neither is refused once the mail comes here.
3. **Fetch the old mail** into each of them, [as below](#mail-from-another-server), and let it go on each hour.
4. **Let the mail come here**, on the page of the domain: **All about it**.
   - If the domain's [DNS is here](domains.md), choose **Let the mail come here**. Innkeeper takes the old `MX` record away, and adds this server to your SPF record.
   - If its DNS is elsewhere, the page shows each record with a button to copy it. Enter them at that provider. If there is an SPF record already, change it to what the page shows: there can be only one.
5. For up to an hour, and with some senders for a day, mail still arrives at the old provider. It is fetched, too. Two weeks later, the fetching ends by itself. Then end the contract there.

Innkeeper looks every five minutes where the mail goes, and later every hour. **Look again** asks at once.

| | |
|---|---|
| **Not used yet** | Its mail goes to another server |
| **Mail comes here** | The `MX` record leads to this server |
| **Mail goes elsewhere** | It came here, and does not any more. What is in the mailboxes stays |

If the mail of a customer's domain came to this server already before they added it, they have to [show that it is theirs](customers.md#whose-domain-it-is) first.

### The records

| Record | For |
|---|---|
| `MX` | Where the domain's mail goes |
| SPF | Which servers may send for the domain. Without it, others take your mail for spam |
| DKIM | The key with which others check your signature. Innkeeper signs each message that leaves |
| DMARC | What others do with mail that only says it is from you. Innkeeper's asks for nothing (`p=none`), and satisfies those that want one. When all your mail arrives well for some weeks, set one of your own with `p=quarantine`, and later `p=reject` |
| `SRV`, `autoconfig` | Mail programs find the server by themselves |
| `webmail` | [Webmail](#webmail) in the browser |

Where the domain's DNS is here, Innkeeper keeps them by itself, and lists them under **Domains** as *Added for mail*. A record of your own always comes first.

## Mailboxes

**Add a mailbox** asks for its name and its domain. It is on the page **Email**, on the page of each site, and in [Find or do](find-or-do.md): type `mailbox lea`. The size and the password are worked out, and stand under **More**.

Then all is there that whoever gets it needs:

- **The password.** One sees it only now. Later, each phone and each program can get one of its own.
- **A code for the camera of an iPhone**, once the domain's page with the settings can be reached. It opens that page with the address filled in, and the phone sets up all but the password. The password is not in the code.
- What other phones, mail programs and the browser need.
- **Copy all of it, to hand it on**: a text with all of that, and with the password. Send it in a way that nobody else reads.

If the domain's mail still arrives elsewhere, or nobody can write to it yet, the window says so, with the way to what is left to do.

Each has a size, 1 GiB unless you choose another. All of a project's mail counts towards its [disk space](disk-limits.md), too. A mailbox that is full refuses new mail, and whoever wrote is told. Some more things to know:

- **`anna+shop@example.com` arrives at `anna@example.com`.** It is handy for shops and newsletters.
- **A removed mailbox** goes with all mail in it, after a week for good. It stays in the backups from before.
- **Every night, all mail is [backed up](backups.md)** with the project, if there is a place for backups. If somebody deleted what they still need, [put the mailbox or one folder back](backups.md#mail): only messages that are missing are added.
- **`postmaster@` and `abuse@`** of each domain have to exist. If you have neither, they go to the contact address of the server.

### Many from a list

**Several from a list** makes up to 1,000 mailboxes at once. Paste a table, or load it from a file: one mailbox on each line, with commas, semicolons or tabs between the fields. Tables that another panel or a spreadsheet saved as CSV are fine. Only the address is needed.

```text
Address;Size in GB;Password;Password there
anna@example.com;5;;her old password
bert@example.com;;;his old password
```

1. **Look at the list** shows what each line becomes. Say what the columns are, if Innkeeper did not guess it.
2. If all mail is to come from one server, enter it. A list can also have a server for each line. Without a column for the password there, the one under *Password* is tried.
3. **Make the mailboxes.** If a line has something wrong, nothing is made until that is mended.
4. **Save the passwords** that Innkeeper made. That is possible only now. Give everybody their own, and delete the file.

### Mail from another server

**Bring its mail from another provider**, on a mailbox, fetches all that is in a mailbox somewhere else, over IMAP: all folders, with what was read, answered and marked. Enter the server's name as it is in the mail program there, and the user name and password.

- **As long as nobody uses the mailbox here, it becomes what the old one is.** Fetch again, and it has also what was deleted or moved there meanwhile. A mailbox that [came from cPanel](moving-here.md) counts as unused, too.
- **Once somebody uses it, new messages are added.** Nothing here is changed, deleted, or comes twice. What you deleted here does not come back.
- **Each hour, for 14 days**, if you want. Innkeeper keeps the password for so long, encrypted, and forgets it then. **Forget the password** does it at once.
- **Nothing changes on the old server.** Nobody has to change their mail program before the DNS leads here.

| | |
|---|---|
| **Google** | [Turn on two-step verification, and make a password for apps](https://support.google.com/accounts/answer/185833). The usual password does not work. A message with several labels comes once for each, and once more in *All Mail* |
| **Microsoft 365, Outlook.com** | Microsoft [takes no passwords](https://learn.microsoft.com/en-us/exchange/clients-and-mobile-in-exchange-online/deprecation-of-basic-authentication-exchange-online) over IMAP any more. Copy the folders with a mail program that has both mailboxes |
| **A server without a valid certificate** | Innkeeper sends no password to it. Use the name that is in its certificate, which is often that of the server and not `mail.example.com` |
| **How long it takes** | As long as the old server needs to send it all: about 15 minutes for 10 GB at 100 Mbit/s. A server fetches for two projects at a time, one mailbox of each. The others wait for their turn |
| **Calendars and contacts** | They are not in IMAP. Save them there |

### Passwords

**One for each phone and program.** Then a lost phone is one click, and all others go on. Innkeeper makes them, shows them once, and keeps only what they are checked against. A mailbox has up to ten, under **Who reads it**, each with the name of what it is for. **Let another phone or program in** makes one more, and **Take back** ends a single one.

There also stands on which day each was last used, for reading mail or for sending. So you see which ones nobody needs any more before you take them back. Innkeeper keeps the day and no more: it is not there to see when somebody reads their mail.

Whoever wants one of their own can type it, from 12 characters on. Most mailboxes are broken into with a password that was used elsewhere, too.

### Phones and mail programs

| | |
|---|---|
| Thunderbird and many others | Address and password. They find the rest |
| iPhone, iPad, Mac | Open `https://autoconfig.example.com/` on the device, enter the address, and install the profile |
| Outlook, and all others | User name: the whole address. IMAP: the server's name, port 993. SMTP: the same name, port 465, with user name and password. Both with SSL/TLS |

You can give the page `https://autoconfig.example.com/` to everybody with a mailbox. It asks for no password. For the older kind there is POP3 at port 995, and sending with STARTTLS at port 587. Nobody can sign in without encryption.

### Webmail

**`https://webmail.example.com/`** has the mail of everybody with a mailbox at `example.com`, in any browser. They sign in with their address and a password of the mailbox. Where the domain's DNS is here, there is nothing to do. If it is elsewhere, enter the record for `webmail` that the page shows. A site of your own with this name comes first, and there is no webmail for the domain then.

**Read it** beside a mailbox opens it without its password, such as for a colleague who is ill. It is for the people of the project who may manage it, for 8 hours, and the audit log says who did it. The staff of a host can do so only in projects that belong to no customer.

In webmail, under **Settings → Filters**:

- **Filters** sort what comes in: into folders, marked as read, or into the bin. They run on the server, so they work while no program is open.
- **Vacation** answers while somebody is away. Whoever writes gets one answer in three days. Lists, robots and what is in Junk get none.

A filter cannot send messages on to somebody else. Make [an address](#addresses-that-lead-to-others) for that: there, Innkeeper sees to it that the next provider takes them.

**Calendars** are not in it, and nobody can change their password there. Contacts, filters and settings are in the project's [backups](backups.md#mail).

After ten wrong passwords in five minutes, an address has to wait. The server's page says nothing about webmail unless something is wrong: `journalctl -t innkeeper-webmail` has who signed in.

For the server: webmail is [Roundcube](https://roundcube.net), and Innkeeper downloads it with the first domain on a server that also has the role *Sites*. Each project has one of its own that runs, as a user who can do nothing else. Do not change its files, as Innkeeper writes them again. A new release of Roundcube comes with one of Innkeeper's.

## Addresses that lead to others

`info@example.com` can lead to one or up to 50 addresses, here or at other providers. If there is a mailbox of the same name, it keeps its mail, and the others get copies.

**Add an address that leads to others** is below the list. For copies of what a mailbox gets, open the mailbox and choose **Send copies to somebody**.

**All other addresses**, on the page of the domain, says who gets what nobody has: refuse it, or let one mailbox take it, along with much spam.

What goes on to another provider gets a sender of this server, such as `SRS0=…@host1.example.com`. Otherwise the next one sees mail for `far.example` that comes from here, and refuses it. A report of failure still finds its way back.

Mailboxes at big providers are strict: if much spam comes to an address that leads there, they hold it against your server. A mailbox here, which the other provider fetches, is better then.

## Spam

**Everything that comes in from other servers is looked at**, by [Rspamd](https://rspamd.com), which Innkeeper installs on the server. One of three things happens to a message:

| | |
|---|---|
| **Clearly spam, or with a program as an attachment** | It is refused, and whoever sent it hears that. Files such as `.exe`, `.js` and `.iso` count as programs, in a ZIP file too |
| **It looks like spam** | It goes into the folder **Junk**, which is emptied after 30 days |
| **All else** | It goes to the inbox |

Nothing is thrown away without a word.

**Each mailbox has its own rules.** Open it, and look under **Spam**:

- **Everything**, **Careful**, **Normal** or **Strict** says how strict it is. *Strict* puts more into Junk, and *Careful* less. With *Everything*, all of it goes to the inbox. A click there counts at once.
- **Always let in, and never** has two lists. **Always comes in** has addresses and whole domains that never go into Junk. It counts only if the message proves that it is from there, as anybody can write a name.
  **Never comes in** has those whose mail is refused.

**The filter learns from people.** Whoever moves spam from the inbox into Junk, or a good message out of it, teaches the server, in any mail program. It uses that once it knows 200 of each kind. What one mailbox teaches goes for all on the server, up to 50 messages a day.

**What an old server brings is never refused as spam**, after a project was switched over from there, and while that server still leads its mail on. It took the message already, and could only send it back to somebody who most likely never wrote it. So spam and programs go into Junk. The filter looks at who brought the message to the old server, as the old server says.

**What looks like spam is not passed on** to addresses at other providers. They would hold it against your server. If the address leads to a mailbox here as well, that one has it in Junk.

### For whoever looks after the server

The server's page in the console says at **What it does → Spam** how many messages the filter learned from, and turns it off and on. It needs about 150 MiB of memory.

- **Your server asks the DNS itself**, as lists of known senders of spam do not answer big public resolvers. If your network lets nobody ask DNS servers directly, Rspamd asks the system's resolver, and the lists say little.
- **Those lists are free for small amounts, and some not for commercial use.** Spamhaus has [its terms](https://www.spamhaus.org/organization/dnsblusage/). If you host many mailboxes for others, read them.
- **What Rspamd's own makers offer besides is off**: a store of others' spam, and lists of their own. They are [not for commercial use](https://docs.rspamd.com/other/usage_policy/).
- **If the filter does not run, mail comes in unlooked at.** After five minutes you get an [alert](monitoring.md).
- Names that only your own network knows, such as those of another mail server in it, go into a file such as `/etc/unbound/innkeeper.d/home.conf`, with a [`forward-zone`](https://unbound.docs.nlnetlabs.nl/en/latest/manpages/unbound.conf.html).
- Your own rules for Rspamd go into `/etc/rspamd/local.d` or `/etc/rspamd/rspamd.local.lua`. Innkeeper writes its own into `/etc/rspamd/override.d`, and those win.
- `journalctl -u innkeeper-mail` says of each message how much it looks like spam, and by which signs. So does the line `X-Innkeeper-Spam` in the message.

## What is sent

- **From a mailbox**, one can write as that mailbox and as the addresses that lead to it, and as nobody else. From where somebody wrote is left out.
- **Each mailbox can write to so many recipients an hour, and all sites and apps of a project together to as many.** How many is in the project's [plan](plans.md): 500 if it does not say. In a project of a [new customer](customers.md#new-customers), all of them together can write to 100. For newsletters, use a service that is made for them.
- **It goes out over IPv4.**

### From sites and apps

**A site can send without any settings and without a password.** It hands the mail to its own server, which sees which project it is from:

| | |
|---|---|
| PHP, WordPress | `mail()` works |
| Programs, workers, jobs, the terminal | `sendmail` works, and so does SMTP to `localhost`, port 25 or 587, with no user name and no encryption |
| [Container apps](container-apps.md) | SMTP to `host.containers.internal` or `host.docker.internal`, port 25 |

The project needs a domain under **Email** first, whether it has mailboxes or not. Without one there is no address that its mail could be from, and it is refused.

**A site can write from any address of the project's domains.** Contact forms like to send as the visitor, which no big provider takes any more. Innkeeper turns that round: the mail goes out as *"Anna via example.com"* from an address of the project, with Anna under *Reply-To*. So it arrives, and an answer goes to her.

A site that sends as a mailbox, with its address and a password, can do that too, like any mail program.

### Who behaves like a spammer is stopped

All projects share the good name of the server's address. One site that is broken into can have everybody's mail refused for weeks. So Innkeeper stops a mailbox, or the sites and apps of a project, at once if one of these is true within an hour:

| | |
|---|---|
| **Nobody is there** | At least 30 of the addresses that it wrote to do not exist, and they are a third of all. That is what an old list of addresses looks like |
| **It looks like spam** | At least 20 of its messages to other servers look like spam, and they are half of all |
| **Too many places** | A mailbox is used from more than 20 networks. Others know its password |

**Whoever is stopped still gets mail, and cannot send.** What still waited for others is held back. The project's owners and the staff get an email, and the project's page **Email** says what was seen, with examples.

**What to do:**

1. Find out what sent it: a site that somebody broke into, a form that robots fill in, or a mail program with an old list.
2. Take back all passwords of a stolen mailbox, and add new ones. Innkeeper asks for that before it can send again.
3. Choose **Let it send again**. What was held back is deleted, unless you choose to send it, too. A message that was just being delivered can be among it, and then arrives twice.

You can do so at any time. A customer can once a day for each mailbox, and then has to ask you.

A newsletter to people who want it shows none of these signs. If a sender is stopped all the same, its list has too many old addresses.

### Through a relay

A sending service, such as Mailgun or Amazon SES, or the server of your provider can bring the mail to others in place of your server. In **Settings → What this server sends**, enter it as the [relay](setup-and-settings.md#email-relay). Then, in **The mail of your projects**, choose **The projects' mail goes through it, too**.

- **The relay must let you send for all domains with mail here.** Most ask you to show that a domain is yours, with a record in its DNS.
- **What SPF needs** is what the relay's provider wants in the SPF record, such as `include:mailgun.org`. Innkeeper adds it to the domains whose DNS is here, and shows it for the others.
- Mail within the server does not go through it, and what comes in does not either.
- The connection is encrypted, and the relay needs a certificate for its name. Otherwise nothing is sent, and `mailq` says why.

## Where is a message?

"I sent it yesterday, and it never came." The project's page **Email** answers that, under **Where is a message?** Enter an address or a part of one, of the sender or the recipient, and choose how many days to look back. It lists each message for each recipient:

| | |
|---|---|
| **In the mailbox**, **Arrived** | It is in the mailbox here, or the next server took it. What that one did with it, such as putting it into its own Junk, nobody but it knows |
| **In Junk** | It looked like spam. Beside it are the signs that Rspamd saw |
| **Waits** | The other server did not take it yet, with its words. It is tried again for five days |
| **Refused**, **Came back** | Your server or the other one did not take it, with its words. Whoever sent it got a report |
| **Not passed on** | It looked like spam, and the address leads to another provider |

This is read from the server's logs when you ask. Innkeeper stores nothing about mail besides, so what the logs forget is forgotten. Customers see only what is from or to their own domains.

### The queue

The server's page in the console shows at **What it does**, under **Mail that waits to be sent**, what still has to be brought to others, for whom, and why. You can have it tried at once, for example after you mended a firewall, or delete it. Whoever sent a deleted message hears nothing.

## The good name of a domain and of the server

Other providers judge each message by who sent it before: by the domain, and by the server's address. Innkeeper watches both.

### Who sends in a domain's name

Anybody can write any sender. Large providers report each day which servers sent mail in your domain's name, and which of them could prove that they may. They send these reports to `mail-reports@example.com`, which Innkeeper reads. The domain's page has them for 30 days, under **Who sends in the name of**.

**Once all your own mail can prove it, have others refuse the rest.** The page says when that is so: after two weeks with reports, if what your server sent passed. Look at the other servers in the list first. If one is a service of yours, such as one for newsletters or invoices, set it up with the records that it gives you. Otherwise its mail is refused, too. Then choose **Have others refuse fakes**. This changes the record `_dmarc` to `p=reject`. If the domain's DNS is elsewhere, enter the record there, as the page shows it. You can take it back at any time.

- **A report counts only if its sender proves who they are.** Otherwise anybody could have the page say anything. That is the spam filter's work, so without it no reports are read.
- **If the domain has a `_dmarc` record of its own**, its reports go where that says. The page shows what to add.
- **Reports about encryption** come to the same address. They say if others could not bring mail here safely, for example because a certificate ran out.

### Whether the server is on a list

Many providers ask lists of known senders of spam about each server that brings them mail. Every six hours, Innkeeper asks three of them about your server's address: [Spamhaus](https://check.spamhaus.org/), [SpamCop](https://www.spamcop.net/bl.shtml) and [PSBL](https://psbl.org/remove). The server's page shows what they say, at **What it does**. If one has the address, you get an [alert](monitoring.md).

If that happens:

1. **Find out what sent the spam**, and stop it. Whoever [behaves like a spammer](#who-behaves-like-a-spammer-is-stopped) has an alert of their own. The address of a new server may have belonged to somebody who sent spam.
2. **Have the address taken off**, by the link beside the list.

"On it as a place without mail" means that the address counts as one of a home. Ask your hoster to change that, or do so at Spamhaus.

A list that "does not answer" refuses whoever asks through a large public resolver, or asks too often. If all your mail goes out through a relay, that is its provider's business, and nobody is asked.

## If something is wrong

| What you see | What to do |
|---|---|
| "the server has no host name of its own" | See [above](#before-the-first-domain-the-server) |
| "another mail server is on this server" | Stop it, such as with `systemctl disable --now postfix exim4`, or remove the domains with mail |
| "there is no certificate for … yet" | The server's name has to lead to the server, and port 80 has to be open. Until then, mail programs warn of the server |
| A mail program says that the password is wrong | The user name is the whole address. Open the mailbox and choose **Let another phone or program in** |
| Your mail arrives as spam | Look at the records first: all four have to be **Found**. Then test with [mail-tester.com](https://www.mail-tester.com). The address of a new server has no good name yet, which takes some weeks |
| Mail is refused with "cannot send mail for now" | The sender was stopped, as it [behaved like a spammer](#who-behaves-like-a-spammer-is-stopped). The page **Email** says why |
| `mail-reports@` cannot be a mailbox | It is where other providers send their [reports](#who-sends-in-a-domains-name) |
| A mail program says "has written to … in an hour, which is the most" | It tries again by itself. More an hour is in the project's [plan](plans.md). If it adds "with all of its mailboxes", the customer is [new](customers.md#new-customers) |
| A site's mail is refused with "may not send mail" | Its project has no domain under **Email** yet |
| A mail program cannot connect at all, but others can | Its address may be banned after wrong passwords: look at [Guard](guard.md) |
| Your mail does not arrive | [Where it is](#where-is-a-message) stands on the page **Email**, and what waits is on the server's page. "Connection timed out" to many servers means that port 25 is closed |
| A good message is in Junk | Move it to the inbox, and add its sender to **Always comes in** |
| Somebody hears that their message "looks like spam" | Add them to **Always comes in**. If that does not help, their mail proves nothing: their provider has to set up SPF or DKIM |
| Others get "please come again" | The domain's mail does not lead here yet as Innkeeper sees it. Choose **Look again** on the page of the domain |

On the server, `journalctl -t postfix/smtpd -t postfix/smtp -t postfix/submission/smtpd` shows each message, `journalctl -u innkeeper-mail` who sent it, and `journalctl -u dovecot` who signed in.
