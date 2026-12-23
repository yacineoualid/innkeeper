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

The console's **Finish setup** page asks the rest, one step at a time. Each step is saved when you choose **Save and continue**, so you can stop and come back: the page opens at the first step not done. The steps are listed on the left; a tick marks those done, and you can go back to any of them.

| Step | What it asks |
|---|---|
| Purpose | Your own apps and sites, or a commercial hosting service |
| Hosting model | Manage only this server, or shared hosting across servers |
| Roles of this server | The jobs this server does, such as web, database or mail. The control plane role is always on |
| Server identity | Host name, public addresses, panel domain, nameservers (an external DNS provider, or this installation), and the contact email for certificates. It starts with what the server detected |
| Email health | Optional checks of outbound port 25 and reverse DNS (see below). Nothing here blocks setup |
| Backups | Where [backups](backups.md) go: a directory on this server, an S3-compatible bucket, or none for now; and how long they are kept. The server tries the place when you save it. Another server over SSH can be chosen, but nothing is backed up there yet |
| Business | Only for a commercial service: legal name, address, country, currency, tax number and regime, invoice numbering, storefront domain and brand colour |
| AI | Optional: an AI provider and its key, or an OpenAI-compatible endpoint, such as Ollama, which may need no key |

Keys and secrets (the S3 secret key and the AI key) are stored encrypted and never shown again. The page only says whether one is stored. To replace one, type a new value; to delete it, choose **Remove the stored key**.

### Review and finish

The last page shows every answer, with **Change** next to each step. Anything missing is listed at the top, with a link to its step, and **Finish setup** stays off until it is fixed.

Finishing:

- stores the profile;
- sets this server's roles to the ones you chose. If you chose none, it keeps the roles the server has. A server keeps the web role while it has hosting accounts;
- shows what was applied now, and what later milestones will do with your answers, such as HTTPS for the panel domain.

The **purpose**, the **hosting model** and **this server's roles** are fixed once setup is finished. Changing the profile will be a guided migration in a later milestone.

Setup can finish before any other server has joined.

## Profiles

| Profile | Purpose | Hosting model | Turns on |
|---|---|---|---|
| Personal server | Your own | This server only | Nothing extra |
| Personal shared | Your own | Shared | Support desk, customer logins, more than one server |
| Commercial single server | Commercial | This server only | Storefront and invoices, support desk, customer logins, resellers |
| Commercial shared | Commercial | Shared | All of these |

The console hides the sections a profile does not use: **Customers and billing** needs the storefront, and **Support** needs the support desk.

## Settings

**Settings** in the console shows the profile, its features, this server's roles and the answers. Owners, system administrators and auditors can read it; owners and system administrators can change it.

Each section that stays editable (server identity, backups, business for a commercial service, and AI) has a **Change** button. **Save** stores the section; **Cancel** leaves it as it was.

While setup is not finished, Settings links to the setup page instead. Until then, the console's Overview takes owners and system administrators to setup, and other pages show a banner. After setup, the Overview shows a **Get started** checklist: add a web server, create a hosting account and invite your team.

## Email health checks

Mail reaches inboxes only if the server can send on port 25 and its addresses have matching reverse DNS. **Run the checks** (in setup, and under Settings) tests:

| Check | Pass | Warning or problem |
|---|---|---|
| Outbound port 25 | A mail server of gmail.com greets this server | The port seems blocked: ask your provider to open it. A warning if the mail servers could not be looked up |
| Reverse DNS of each public address | The address's name points back to the address, and is the host name | No name, or a name that does not point back: ask your provider to set the PTR record to the host name. A warning if the name is not the host name |

The checks take up to 20 seconds, and run one at a time. Their results are advice.

## Answer in a file

The installer's `--config` option, or `innkeeper-core setup-answers` on the main server, stores the answers from a YAML file. See [Installation](installation.md#answer-the-setup-questions-in-a-file).

## Audit log

Saving answers, storing or removing a secret, finishing setup and changing a server's roles are recorded in the audit log, without the secrets' values. Answers stored with `setup-answers` are recorded without a user.

## If something goes wrong

| Message | What to do |
|---|---|
| "setup needs N more answer(s)" | Open the steps listed on the review page and complete them. |
| "the purpose, the hosting model and this server's roles are fixed once setup is finished" | These answers cannot change now; a later milestone adds a guided migration. |
| "… has N hosting account(s), so it keeps the web role" | Choose the web role in **Roles of this server**, or remove the accounts first. |
| "the email checks are already running" | Wait for the running checks to end, then try again. |
| A field is refused, such as "Host name: …" | The message says what is expected; fix the field and save again. |
