# Setup and Settings

After the [installer](installation.md), setup asks what the installation is for and how it is run. The answers choose a **profile**, which decides which sections the console shows. Owners and system administrators can change most answers later under **Settings**. The decisions behind it are in [ADR-0014](../adr/0014-installer-setup-wizard-and-profiles.md).

## Part 1: the setup link

The installer prints a one-time setup link. It opens three pages:

1. **Welcome**, with the language. English is the only one for now.
2. **Main or secondary server.**
   - *This is the main server*: go on to create the first administrator.
   - *Add this server to an existing Innkeeper*: the page explains how to make a join token on the main installation and run the installer with `--join`. Nothing is stored.
3. **The first administrator**: your name, email address and a passkey. See [First administrator](first-administrator.md).

You are then signed in, and the console opens the rest of setup.

## Part 2: the setup questions

The console's **Finish setup** page asks the rest, one step at a time. Each step is saved when you choose **Save and continue**, so you can stop and come back: the page opens at the first step not done. The steps are listed on the left, and you can go back to any of them. A tick marks those that are done, with nothing missing.

| Step | What it asks |
|---|---|
| Purpose | Your own apps and sites, or a commercial hosting service |
| Hosting model | Manage only this server, or shared hosting across servers |
| Roles of this server | The jobs this server does, such as web, database or mail. The control plane role is always on |
| Server identity | The public addresses, and who serves [DNS](domains.md): an external provider, or this installation with name servers of its own. A host name and a contact email for certificates are optional. It starts with what the server detected. It also shows [the panel's address](installation.md#the-panels-address), which the installer sets |
| Email | Optional: the [relay](#email-relay) through which Innkeeper writes to administrators when [something is wrong](monitoring.md#alerts), a [watchdog](monitoring.md#if-innkeeper-itself-is-gone) outside, and checks of outbound port 25 and reverse DNS (see below). Nothing here blocks setup |
| Backups | Where [backups](backups.md) go: a directory on this server, an S3-compatible bucket, or none for now; and how long they are kept. The server tries the place when you save it. |
| Business | Only for a commercial service: legal name, address, country, currency, tax number and regime, invoice numbering, storefront domain and brand colour ([Brands](brands.md) has more of the look). After setup, who sells is under [Seller and taxes](products-and-prices.md#who-sells) |
| AI | Optional: an AI provider and its key, or an OpenAI-compatible endpoint, such as Ollama, which may need no key. The model and its budget come after setup: see [Ask an AI](assistant.md) |

Keys and secrets (the S3 secret key, the AI key and the relay's password) are stored encrypted and never shown again. The page only says whether one is stored. To replace one, type a new value; to delete a key, choose **Remove the stored key**. The relay's password goes with its user name, and the AI key with its provider: with another one, it has to be entered again.

### Review and finish

The last page shows every answer, with **Change** next to each step. Anything missing is listed at the top, with a link to its step, and **Finish setup** stays off until it is fixed.

Finishing:

- stores the profile;
- sets this server's roles to the ones you chose. If you chose none, it keeps the roles the server has. A server keeps the web role while it has hosting accounts;
- shows what became of your answers.

The **purpose**, the **hosting model** and **this server's roles** are fixed once setup is finished. Only a personal server can [let customers in](#let-customers-in) later.

Setup can finish before any other server has joined.

## Profiles

| Profile | Purpose | Hosting model | Turns on |
|---|---|---|---|
| Personal server | Your own | This server only | Nothing extra |
| Personal shared | Your own | Shared | Support desk, customer logins, more than one server |
| Commercial single server | Commercial | This server only | Storefront and invoices, support desk, customer logins, resellers |
| Commercial shared | Commercial | Shared | All of these |

[The menu](the-menu.md) has only what a profile uses: **[Customers](customers.md)** and **[Plans](plans.md)** are there for shared and commercial hosting, what is under *Money* needs the storefront, and **Tickets** the support desk.

### Let customers in

A personal server becomes a shared one under **Settings → What it is for → Let customers in…** Nothing is turned off, and your projects stay as they are. What changes:

- The console has [Customers](customers.md) and [Plans](plans.md), with three plans to begin with.
- A new project gets a plan, or the standard limits, and no longer the whole server.
- **Projects that may use the whole server** are listed there, as they can make the projects of customers slow. **Limits…** gives each a plan, or limits of its own. The list is gone once all have some.

**Back to a personal server…** is there while you have no customers. Customers and plans are out of sight then. A project that has a plan keeps what it says, as limits of its own, and your plans are there again if you let customers in once more.

### Sell from this server

If you have customers already and want to sell to them, press **Settings → What it is for → Sell from this server…** The installation becomes a commercial one. What changes:

- The console has [*Money*](products-and-prices.md): products with prices, your terms, and who sells. Look through **Seller and taxes** first, as the setup did not ask you for it.
- You can give customers products. Those of today stay as they are, with their projects, and nobody pays anything by this.

**Stop selling…** is the way back, while no customer has a product, and as long as you wrote no [bill](bills.md): bills have to be kept for years. *Money* is out of sight then. Your products, prices and terms are kept.

A personal server [lets customers in](#let-customers-in) first.

## Settings

**Settings** in the console has what was said once and holds until somebody changes it. Each is a sentence, such as *New sites get a name below example.site*, with a button that opens a window for it. Owners, system administrators and auditors can read them; owners and system administrators can change them.

| Group | What is in it |
|---|---|
| **This installation** | What it is for, the panel's address, the name servers, this server's addresses, new sites, whether customers bring their own sites, and the contact for certificates |
| **Email** | What this server sends, the mail of your projects, and who hears of it if this server is off |
| **Backups** | Where they go, how long they stay, Innkeeper's own, and the recovery kit |
| **AI** | Whose model is asked, what it may cost, and what it does for your customers |

**Find a setting** knows other words for each, such as *SMTP* or *S3*. It also says what is set on another page, such as the name on your bills, and leads there. What each server does is on [its own page](servers.md#one-server).

While setup is not finished, Settings links to the setup page instead. Until then, the console's Overview takes owners and system administrators to setup, and other pages show a banner. After setup, the [overview](overview.md#the-beginning) has what is left of the beginning, one thing at a time.

## Addresses for new sites

Each site has an address from the start, so that it can be seen before a domain leads to it. Without further ado, that is a name at [sslip.io](https://nip.io/), a free service that somebody else runs. If you host for others, use a domain of yours: under **Settings → New sites**, choose **Use a domain of yours…** A new site is at a made-up name below it then, such as `quiet-otter.sites.example.com`. This holds for the sites that customers make as well, and for those from [the shop](shop.md).

1. **Choose the domain.** Best is one that is used for nothing else, such as `example-sites.com`. Strangers put their pages there. If one of them is bad, lists of dangerous sites may name the whole domain, and with it your own site or your mail. It cannot be the panel's domain, nor one above or below that.
2. **Have all names below it lead here.** The page shows the record to enter where the domain's DNS is, such as `*.sites.example.com A 203.0.113.10`.
3. **Wait until it leads here.** **Look again** asks at once; Innkeeper looks every ten minutes besides. Until then, and if it stops leading here, new sites are at sslip.io.

- **Nobody chooses these names**, so nobody gets `your-bank.sites.example.com`. No name is given twice, also after a site is gone.
- **Search engines are told not to list them** (`X-Robots-Tag: noindex`). Once a site has a domain, it is found by that.
- **A site keeps its address**, also when it gets a domain, or when you choose another domain for new sites. Leave the old record in the DNS as long as sites are there.
- **Certificates**: if the domain's DNS is [here](domains.md), and belongs to you and not to a customer, one certificate is for all of them, and the first visitor waits for nothing. Otherwise each site gets its own. Let's Encrypt gives [50 a week for one domain](https://letsencrypt.org/docs/rate-limits/).
- **Customers** cannot add a name below the domain to their sites, nor the domain itself.

## Customers bring their sites

Under **Settings → Customers bring their own sites**, you say who moves the websites of new customers here: they do it themselves, with the backup that their old cPanel makes, or you do it for them. They can, unless you turn it off. What it is like for them, and what holds them to their plan, is in [Move accounts here](moving-here.md#8-customers-bring-their-sites-themselves).

## Innkeeper itself

Among the backups, **Innkeeper itself** says when Innkeeper was backed up. Under **The key to all of it**, an owner can download the **recovery kit**, which opens the backups when the server is lost. See [Innkeeper's own backup, and the recovery kit](recovery.md).

## Email relay

Innkeeper writes to **owners and system administrators** when something needs them: a site that is down, a disk that fills up, a service that stopped ([alerts](monitoring.md#alerts)), or a [backup](backups.md#when-you-hear-about-it) that failed. It sends these emails through the SMTP relay of your email provider or of a sending service. Customers get emails [about their own projects](customers.md#who-gets-which-emails), and [a link when they have lost their passkeys](customers.md#when-somebody-has-lost-their-passkeys). Without a relay nobody is written to, and only the console shows what is wrong.

Under **Settings → What this server sends**, or in the setup wizard:

| Field | What |
|---|---|
| Relay | Its host name, such as `smtp.example.com`. Empty for none |
| Port | 587 when left empty |
| Emails are from | An address that the relay lets you write from |
| User name | Often the address itself. Empty for a relay that asks for no password, such as one in your own network that knows this server's address |
| Password | Only with a user name. Many providers want one made for this, an **app password** |

In **Settings → The mail of your projects**, **The projects' mail goes through it, too** is for servers that cannot send [mail of the projects' domains](mail.md#through-a-relay) by themselves.

**Send a test email** sends one to your own address, through what is saved. If the relay refuses it, the page shows the relay's own words, which often say what to do.

**Customers get their emails from you**: the name of the sender is the one under **Seller and taxes**, and answers go to the email address there. They know you, and not Innkeeper. The address of the sender is the relay's, so take one of your own domain. What you and your staff get comes from *Innkeeper*, as it does for everybody if you sell nothing.

**The connection is always encrypted.** On port 465, TLS begins at once. So it does on other ports that end in 465, such as 2465. On every other port the relay must offer STARTTLS. The certificate must be valid for the relay's name and from an authority that this server trusts. For a relay of your own with an authority of your own, add that authority to the server's trust store and restart `innkeeper-core`.

The password goes only to the relay that it was entered for: with another host, port or user name, Settings asks for it again.

### What works with which provider

| Provider | |
|---|---|
| A sending service, or a mailbox at a hosting provider | Usually a host name, port 587 or 465, a user name and a password. Services want you to confirm the domain that you send from first |
| Gmail, Google Workspace | `smtp.gmail.com`, port 587 or 465, your address, and a 16-character app password. That needs 2-Step Verification |
| Amazon SES | `email-smtp.<region>.amazonaws.com`, port 587, or 465 for TLS from the start. The user name and password are SMTP credentials made for this in SES, not an access key |
| Microsoft 365 | **Not with a mailbox and its password** (`smtp.office365.com`): [Microsoft is ending passwords for SMTP](https://techcommunity.microsoft.com/blog/exchange/updated-exchange-online-smtp-auth-basic-authentication-deprecation-timeline/4489835). From the end of December 2026 they are off until an administrator turns them on again, and new organisations do not get them. What works instead is an [SMTP relay with a connector](https://learn.microsoft.com/en-us/exchange/mail-flow-best-practices/how-to-set-up-a-multifunction-device-or-application-to-send-email-using-microsoft-365-or-office-365) that knows this server by its fixed public address: the host is your domain's MX record, such as `example-com.mail.protection.outlook.com`, the port 25, and the user name stays empty. The server must be able to open port 25 ([the checks below](#email-health-checks) tell) |

### If an email cannot be sent

It is tried again for a few hours, unless the relay says that this is no use. Settings, and the console's Overview, show why the last one failed. Once the relay is corrected in Settings, what is wrong is told again. Each email is also a job on the **Jobs** page, with its text.

## Email health checks

Mail reaches inboxes only if the server can send on port 25 and its addresses have matching reverse DNS. **Run the checks** (in setup, and under **Settings → The mail of your projects → Would it arrive?**) tests:

| Check | Pass | Warning or problem |
|---|---|---|
| Outbound port 25 | A mail server of gmail.com greets this server | The port seems blocked: ask your provider to open it. A warning if the mail servers could not be looked up |
| Reverse DNS of each public address | The address's name points back to the address, and is the host name | No name, or a name that does not point back: ask your provider to set the PTR record to the host name. A warning if the name is not the host name |

The checks take up to 20 seconds, and run one at a time. Their results are advice.

## Answer in a file

The installer's `--config` option, or `innkeeper-core setup-answers` on the main server, stores the answers from a YAML file. See [Installation](installation.md#answer-the-setup-questions-in-a-file).

## Audit log

Saving answers, storing or removing a secret, finishing setup and changing a server's roles are recorded in the audit log, without the secrets' values. When the relay changes, its host is recorded too. Answers stored with `setup-answers` are recorded without a user.

## If something goes wrong

| Message | What to do |
|---|---|
| "setup needs N more answer(s)" | Open the steps listed on the review page and complete them. |
| "the purpose, the hosting model and this server's roles are fixed once setup is finished" | These answers cannot change now; a later version will guide through it. |
| "… has N hosting account(s), so it keeps the web role" | Choose the web role in **Roles of this server**, or remove the accounts first. |
| "the email checks are already running" | Wait for the running checks to end, then try again. |
| "enter the password again, as the relay or the user name is another one" | The stored password belongs to the old relay. Type the one for the new relay. |
| "… refused the user name or the password" | Make an app password at the provider, or turn SMTP on for the mailbox. |
| "… did not answer. A firewall may be in the way" | Many server providers block port 25, some also 465 and 587. Ask them to open it, or use another port that the relay offers, often 2525 or 2587. |
| "… does not offer encryption on port …" | Use the relay's port 587 or 465. Innkeeper sends nothing unencrypted. |
| A field is refused, such as "Host name: …" | The message says what is expected; fix the field and save again. |
