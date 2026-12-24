# 0030. The panel's own address, the exit check and the first release

- **Status**: Accepted (2026-12-24)
- **Date**: 2026-12-24

## Context

Slice 11 of the [P1 plan](../p1-plan.md) ends P1. It asks for the **exit check** and for `v0.1.0`:

> From a fresh VPS, a developer runs WordPress, a Laravel app, a Node.js app and a Compose app with HTTPS and nightly backups in under 15 minutes.

What exists: a browser test of 52 steps that passes on Ubuntu 24.04 and AlmaLinux 9.9. It takes half an hour, starts from prepared setup answers, and checks each part in depth. Nobody had gone the way of a newcomer: a new server, an empty wizard, and four apps one after the other. For this design, Claude did that in the lab, with a clock.

- **The time is no problem.** Install, wizard, four apps and a backup took 2 minutes 42 seconds on Ubuntu with 2 processors and a line of 100 Mbit/s, and 3 minutes 18 seconds on AlmaLinux ([the lab](#the-lab)). The server downloaded about 360 MB.
- **The way there has faults** that the long test cannot see, as it starts elsewhere:

  | What a newcomer meets | State |
  |---|---|
  | WordPress as the first app of a new server can wait 15 minutes, then fail: its installer started before MariaDB was there, and its sandbox never saw the database | Fixed |
  | The charts of a project are wider than their column, and cover each other, until the page refreshes | Fixed |
  | **The panel has no address of its own.** One reaches it through an SSH tunnel, or with a certificate that one brings | This slice |
  | The wizard demands a domain for the panel and then does nothing with it | This slice |
  | The wizard ticks the AI step although nothing was chosen, and then refuses to finish | This slice |
  | "No certificate yet" stands beside sites that have one, for minutes | This slice |
  | A project's page is ten screens long | This slice, if the owner agrees (Q2) |
  | "Sites and apps arrive in milestone P1", and other notes from the past | This slice |
  | On AlmaLinux, a running app loses MariaDB when MariaDB restarts: its sandbox shows the old socket | This slice |
  | On a plain AlmaLinux, projects have no `git` | This slice |

**The panel's address was promised for P1 and forgotten.** The development plan says: "If the hostname resolves to the server, the URL already has a Let's Encrypt certificate" (§3.1). The installer says "until the edge arrives". The edge arrived in slice 1, and no slice took on the panel. ADR-0009 left a question open for it: how does a new server without a name get one? Browsers allow passkeys only under a name with a trusted certificate, or on `localhost`, and a passkey belongs to the name that it was made under.

## Decision

### The panel's own address

1. **The edge serves the panel**, on port 443, at a name of its own (Q1):

   ```bash
   sudo bash install.sh --domain panel.example.com
   ```

   - The installer says which DNS record to add if the name does not lead to this server yet.
   - **First the certificate, then the address.** The installer has the edge get the certificate, and only then prints the setup link, with that address. A certificate proves that the name and the ports are right, because Let's Encrypt came to the server through them.
   - If there is no certificate after two minutes, the installer says why and falls back to the SSH tunnel. The same command later tries again.
   - `--tls-cert` and `--public-url` stay, for those with a certificate or a proxy of their own.
2. **Without a domain, the panel gets a name from sslip.io**, such as `panel.203-0-113-5.sslip.io`, which leads to the address in it (Q1). This is what ADR-0009 recommended.
   - The installer says what that means: somebody else's service answers for the name. Whoever controls it could send visitors elsewhere. One's own domain is better, and the console says so until there is one.
   - All users of the service share one limit at Let's Encrypt. It was raised [to 250,000 certificates](https://nip.io/), but not further. If it is reached, the tunnel is left.
   - `--local` leaves the panel on the server's loopback address, for those who do not want it on the internet.
3. **The control plane has a door for the edge only**: a Unix socket that accepts connections from the edge's user. What comes through it carries the visitor's address, and nowhere else is such a statement believed. Without this, everybody would come from `127.0.0.1`: one person who guesses would slow down all others, and Guard could ban nobody. In the lab, that is what happened.
4. **No site can stand below the panel's name.** A page at `blog.panel.example.com` may ask a browser for a passkey of `panel.example.com`. The control plane would refuse what comes of it, as it looks at the page's address, but nobody should be asked. So projects cannot have the panel's domain or one below it. This is also why the name above begins with `panel.`: the sites' previews are not below it.
5. **Another address later** means another passkey. The installer, run again with a new `--domain`, prints a link with which the owner makes one there. Others get theirs with `innkeeper-core recovery-url`. Doing that in Settings, for everybody at once, comes later.

### What a newcomer meets

6. **The wizard asks only what matters now.**
   - It shows the panel's address and does not ask for it.
   - A step has its tick when its answers are there, and AI starts with "None".
   - The contact address for certificates is optional. Let's Encrypt [stopped writing](https://letsencrypt.org/2025/06/26/expiration-notification-service-has-ended) about certificates that expire in June 2025, and passes given addresses on to a mailing list. Innkeeper's own alert tells of a certificate that is not renewed (ADR-0029). The edge no longer waits for an address before it gets certificates.
7. **A project's page gets sections**, each with an address of its own (Q2): *Overview* (what needs attention, charts), *Sites*, *Apps* (the catalogue, processes, container apps), *Databases*, *Files and access* (files, terminal, SSH), *Backups* and *Settings*. The cards stay as they are.
8. **What is out of date goes**: the notes about P1 in the console, the README, the status, and the guides' words on P0.

### The exit check

9. **It is a test of its own**, beside the long one, because both need a new server. It goes the way of the lab: an empty wizard, a project, the four apps, and a backup by hand to show that the nightly one will work. It uses the panel's own address, and asks every app over HTTPS and checks its certificate.
10. **The clock starts with the installer.** The check fails after **8 minutes**, not 15: the test types at once, and a person has to read. It writes down how long each part took, so that a part that gets slower shows.
11. **It runs in two places.** In the server checks, on Ubuntu 24.04 and AlmaLinux 9, with a test authority for certificates. And **against a real server**, from anywhere: it needs only the setup link, since the panel has an address now. There it uses Let's Encrypt and the sites' preview names.

### The first release

12. **What `v0.1.0` waits for** (Q5): the exit check has passed on two rented servers, one of each system, installed from a published pre-release (`v0.1.0-rc.1`), and the owner has gone the way once by hand, with the guide. It does not wait for the project's domain, disk quotas (slice 12) or NGINX (slice 13).
13. **What "alpha" means**, in the README, the release notes and the guide:
    - for one's own sites, on one server, with a backup somewhere else;
    - from `v0.1.0` on, every release can be installed over the one before, and keeps the data. The server checks install the last release and upgrade it, from the first one on;
    - no promise yet that the API, the command line or the settings stay the same;
    - only the newest release gets security fixes;
    - a list of what is missing: email and DNS hosting, disk quotas, more than one server for projects.
14. **User docs for the personal server**: a guide "Your first server", from renting one to four apps, that follows the exit check step by step; and the list of what is missing. Each guide of P1 is read once more against the product.
15. **The way into `main`** (Q3). About 70 pull requests wait, most of them on top of another, with some 390 commits. They merge into `main` without conflicts, but for `docs/STATUS.md`. One more pull request brings everything together, and the checks run on what will be `main`. The owner merges it with a merge commit, which keeps every commit and its message. The others are then closed with a note that says where they went.
16. **The repository becomes public** before the pre-release (Q4). Then GitHub's runners cost nothing, a release is signed, and the installer can download it. A search of the whole history and of all pull requests, for the usual forms of keys and for private addresses, found only invented ones in tests. The pull requests, their comments and the checks' logs become public too. About 50 comments there say that the account's payments failed; Claude wrote them and can delete them before.

### Pull requests

1. What the first journey found: WordPress on a new server, the charts. *Done: PR #90.*
2. The panel's own address: the edge, the door in the control plane, the installer.
3. The wizard, certificates shown at once, texts from the past, and AlmaLinux: MariaDB's socket, and `git`.
4. The project's page in sections.
5. The exit check, on both systems and against a real server.
6. The guide, the README, what alpha means, the upgrade check, and the threat note for a panel on the internet.
7. Everything into `main`.

Then, with the owner: the pre-release, the two servers, and `v0.1.0`.

### Not in this slice

- **Telling the administrator that there is a newer release**, and installing it from the console (plan §7.26). Until then, the guide says how to have GitHub write about releases.
- **Changing the panel's address in Settings** (decision 5).
- **Package repositories and an address for the installer** under the project's domain, which waits for the domain (D2). The installer comes from GitHub until then.
- **A sign-in without a name**, for servers that are cut off from the internet (ADR-0009, option C).

## Questions for the owner (decided as recommended, 2026-12-24)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **The panel's address** (decisions 1 and 2) | (a) In this slice: one's own domain, and without one a name from sslip.io. (b) In this slice, but only with one's own domain; the tunnel otherwise. (c) After `v0.1.0`; the tunnel until then | **(a)**. It is the first thing that a newcomer meets, and a passkey made in the tunnel is lost once the panel gets its address |
| Q2 | **The project's page in sections** (decision 7) | (a) Before `v0.1.0`. (b) Later | **(a)**. With four apps the page is ten screens long, and bookmarks and the guide will point to its parts |
| Q3 | **The way into `main`** (decision 15) | (a) One pull request with everything, checked as a whole. (b) One after another, about 70 merges | **(a)**. The checks then run once, on what will be released |
| Q4 | **The repository** (decision 16) | (a) Public before the pre-release. (b) Private for now: `v0.1.0` is unsigned, is downloaded by hand, and GitHub's checks need the account's billing repaired | **(a)**. An alpha is for others to try |
| Q5 | **What `v0.1.0` waits for** (decision 12) | (a) The exit check on two rented servers. (b) The project's domain too. (c) Neither: the checks on GitHub are enough | **(a)**. Real certificates, a real network and a real restart have never been tried |

## The lab

Systems with systemd in Claude's container, with Pebble as the authority for certificates. A browser did the clicking, on 2026-12-24.

| | Ubuntu 24.04, 4 processors | Ubuntu 24.04, 2 processors, 100 Mbit/s | AlmaLinux 9.9, 4 processors |
|---|---|---|---|
| The installer | 23 s | 21 s | 50 s |
| The wizard, and a project | 10 s | 9 s | 9 s |
| WordPress, with Apache, PHP and MariaDB | 53 s | 56 s | 74 s |
| Laravel, with its worker and scheduler | 13 s | 13 s | 13 s |
| A Node.js app, with Node.js | 8 s | 11 s | 5 s |
| A Compose app: nginx and PostgreSQL, with Podman | 24 s | 39 s | 36 s |
| A backup | 13 s | 13 s | 11 s |
| **Together** | **2 min 24 s** | **2 min 42 s** | **3 min 18 s** |

- **The container is kinder than a rented server**: its disk is in memory, it has 16 GB, and names need no DNS. The Node.js app's one file was put in place from outside, not through the panel.
- **The race for MariaDB** showed on the second system, where the server was slower, and not on the first. With the correction, it is gone on both.
- **The panel through the edge** works with the edge as it is: a certificate, a passkey made at the address, the `__Host-` cookie, and the terminal's live connection. Everybody's address was `127.0.0.1` (decision 3).
- **An app's sandbox and MariaDB's socket**: after a restart of MariaDB, the app of an Ubuntu server still reaches it, and that of an AlmaLinux server does not. Ubuntu keeps the socket in a folder of its own, which the sandbox shows; AlmaLinux keeps it among the data, so the sandbox shows the file alone.

**Not tried**: Let's Encrypt, sslip.io's name for the panel, a real network, SELinux, and the release workflow, which has never run with a tag.

## As it was built (2026-12-24)

Building it brought these refinements.

- **Decision 1**: the installer stops at the authority's first refusal and says why, after some seconds, instead of trying for two minutes. Let's Encrypt allows only five failures an hour for a name.
- **Decision 6**: the server's host name is optional too. Nothing needs it before there is email hosting.
- **Decision 7**: there is no section *Settings* yet. Limits and removal are in the console, so nothing would be in it.
- **Decision 9**: after the check, something happens to the server, and all four apps must still answer: the installer runs once more on Ubuntu, and the machine restarts on AlmaLinux. In the lab, the first restart ever tried found a fault. The container app stayed away, because Podman tells systemd that a container runs and ends at once, and a systemd that is busy then takes the start for failed. It could happen at any other start too, only more rarely.
- **Decision 13**: the update from the last release is a job of its own. The release goes the way of its own exit check, and then this commit's packages are installed over it. For that, what is built after a release needs a higher version than it has: `0.1.1-dev.5`, where git's own `0.1.0-5-g…` counts as older than `0.1.0`.
- **For a panel on the internet**, two limits were too wide: a stranger could send requests of 4 MiB, which are held in memory, and a handful of addresses could keep everybody from signing in. Both are mended ([threat note](../security/threat-note-identity.md#the-panel-on-the-internet)).
- **The prototypes are not in releases.** The panel's address showed strangers a page for developers and a shop with made-up prices.

## Consequences

- A newcomer opens a link and has a panel with HTTPS, with nothing to set up on their own computer.
- The panel is on the internet from the first minute, and names in certificates are public, so robots will find it at once. It has no passwords to guess, the setup link works once, and Guard and the limits on requests see real addresses (decision 3). The threat note gets a section on it.
- Without a domain, the panel depends on a service that Innkeeper does not run.
- The edge becomes the way to the panel too. If it is broken, `innkeeper-core` can still be reached on the server's loopback address, but passkeys do not work there: `innkeeper-core` on the command line does.
- The exit check needs a new server of its own in the server checks: two more jobs of a few minutes.
- ADR-0009's open question is answered: its options A and B, and C later.

## Alternatives considered

- **The panel on port 8443 with a certificate of its own from Let's Encrypt.** A second program that gets certificates, and a port that some networks close.
- **A certificate for the address itself.** Let's Encrypt [issues them](https://letsencrypt.org/2026/01/15/6day-and-ip-general-availability), but browsers allow no passkeys without a name.
- **A one-time code for the first sign-in**, and a passkey later. It is needed for servers without internet some day. For everybody else, it is a weaker way in.
- **Making the long browser test the exit check**, as the plan had it. It takes half an hour and starts from prepared answers. The faults above are what it did not see.
- **Merging each pull request on its own.** Each would need its checks on `main`, and only the last state was tried as a whole on both systems.
