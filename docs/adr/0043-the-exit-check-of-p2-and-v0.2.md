# 0043. The exit check of P2, and v0.2

- **Status**: Proposed (decided by the owner on 2026-12-25, accepted with its merge)
- **Date**: 2026-12-26

## Context

The eleventh and last slice of the [P2 plan](../p2-plan.md). P2 is done when this is true ([development plan](../02-development-plan.md)):

> 200 test accounts on one 8-core server pass the noisy-neighbour tests; restoring any object works; email passes SPF, DKIM, DMARC and reverse DNS checks.

[ADR-0030](0030-the-exit-check-and-the-first-release.md) set how P1 shows its exit: a check that does what the guide says, on both systems, on every change that matters, and the same check against a rented server before a release. P2 does it in the same way.

Its slices each have their checks. What nobody had tried is all of it together: a server full of projects, and the way of a host from a new server to the first customer.

## Decision

### The check

1. **One check with two parts**, on a new server of its own (`web/e2e/tests/host.spec.ts`, `make host-check`), on Ubuntu 24.04 and AlmaLinux 9.
2. **The first customer.** The host answers the wizard with name servers of their own, makes plans, and adds a customer. From there on it is the customer, in a browser of their own: a project, their domain from another provider, WordPress on it, a mailbox, and the mail comes here. It goes the way of a new guide, [Your first customer](../admin/first-customer.md), and changes when the guide does. Then a message comes in and one goes out. A spam filter, which knows no more of the domain than anybody finds in the DNS, has to say that SPF, DKIM and DMARC pass, and that SPF does not from another address.
3. **The full server.** 200 projects, each with a site, every fifth of them static, the others with a PHP page that works for 15 milliseconds and writes a file. Visitors ask for 20 pages a second all over them. Each has the plan *Small*, as a customer's would. Then 20 of the projects behave badly: 4 use the processor, 4 the memory, 4 the disk, 4 start processes without end, and 4 have more visitors than they can serve. First one kind after the other, then all at once.
   - **Beside one kind**, half of the others' pages come within twice their usual time and 10 milliseconds, as beside a single neighbour in [ADR-0035](0035-plans-and-a-fair-share.md).
   - **Beside all 20 at once**, the same on 8 processors, which is what P2 promises. GitHub's machines have 4, so there it may be twice as long.
   - **No page fails.**

### What was lost comes back

4. **A removed site and a removed domain can be put back for 30 days.** All else could be already: files, databases, volumes and mail from a [backup](0028-backups.md), a removed project, and the server. But a site is not in a backup as such. Its files are, and its settings only as a document that a person cannot use. So whoever removed the wrong site had to remember its domains, its rules and its PHP settings, and for a domain every single record. Now both keep that for 30 days. **Put back** asks for all that a new one asks for: a place in the plan, and a domain that nobody else has by then. What does not come back is said.

   It does not come from the backup, because Innkeeper has it at hand. After the loss of the server it does, as Innkeeper's own backup has it.
5. **Backups to another server over SSH are not offered any more.** The wizard had them as "comes in a later version" since P0. They would be worse than what there is: the server would have a key to the other one, and with it whoever breaks in. They could delete the backups before they do harm here. A bucket keeps old versions of what is deleted, and its key opens nothing else. Whoever has a second server can run one for S3 on it. The guide says how.

### What stays open

6. **Mail to the big providers, and 8 processors, take a real server.** Nobody outside takes mail from GitHub's machines, whose port 25 is closed. So the owner does this once on a rented server with a name and an address of its own, before `v0.2.0`:
   - `make host-check` with 200 projects on 8 processors;
   - a message from a new mailbox to an address at Google, Microsoft, and one more. Their pages show whether SPF, DKIM and DMARC pass, and where it arrives.
7. **`v0.2` is still an alpha**, and says so. It lets customers in, and has their mail and DNS, but nobody has run it for months with strangers on it. [What alpha means](../alpha.md) says what one may count on.

## Questions for the owner (decided as recommended, 2026-12-25)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **Where does a removed site come back from?** | (a) From Innkeeper itself, for 30 days. (b) From a backup of its project. | **(a)**. It takes a second, needs no place for backups, and changes nothing else in the project. |
| Q2 | **Backups over SSH?** | (a) No longer offered. (b) Built now. | **(a)**, for the reasons in decision 5. |
| Q3 | **How bad may a full server be?** | (a) As decision 3 says. (b) No slower at all. | **(a)**. Twenty projects that want all of it get their share, as others do. |
| Q4 | **What is `v0.2`?** | (a) An alpha with customers. (b) A beta. | **(a)**. A beta comes with the shop, and with people who used it. |

## Pull requests

1. This design.
2. What was lost comes back: sites and domains; backups over SSH go.
3. The first customer: the guide, and the first part of the check.
4. The full server: the second part, and what it found.
5. `v0.2`: what alpha means, the guides, the status.

## The trial

200 projects on GitHub's machines with 4 processors and 12 GB of memory (2026-12-26). The projects had no plan yet, so nothing held the four with the disk back. Times are for pages that work for 15 milliseconds.

| | Ubuntu 24.04: half within | 95 of 100 within | AlmaLinux 9: half within | 95 of 100 within |
|---|---|---|---|---|
| All behave | 18.7 ms | 20.9 ms | 17.2 ms | 18.5 ms |
| 4 use the processor | 22.6 ms | 31.2 ms | 18.3 ms | 30.2 ms |
| 4 use the memory | 19.0 ms | 21.3 ms | 17.2 ms | 18.5 ms |
| 4 use the disk | 20.8 ms | 775 ms | 17.3 ms | 102 ms |
| 4 start processes | 23.8 ms | 30.9 ms | 19.2 ms | 29.1 ms |
| 4 have too many visitors | 25.2 ms | 35.6 ms | 21.2 ms | 41.5 ms |
| All 20 at once | 41.0 ms | 798 ms | 20.8 ms | 96 ms |
| Afterwards | 18.9 ms | 21.3 ms | 17.2 ms | 18.5 ms |

With the plan *Small* for each project, as the check has it since:

| | Ubuntu 24.04: half within | 95 of 100 within | AlmaLinux 9: half within | 95 of 100 within |
|---|---|---|---|---|
| All behave | 19.5 ms | 20.3 ms | 18.0 ms | 18.9 ms |
| 4 use the processor | 23.4 ms | 32.4 ms | 19.1 ms | 31.3 ms |
| 4 use the memory | 19.5 ms | 20.5 ms | 17.8 ms | 18.8 ms |
| 4 use the disk | 19.5 ms | 36.5 ms | 17.9 ms | 19.5 ms |
| 4 start processes | 24.5 ms | 33.2 ms | 20.1 ms | 32.7 ms |
| 4 have too many visitors | 26.3 ms | 38.2 ms | 22.5 ms | 46.1 ms |
| All 20 at once | 34.6 ms | 72.4 ms | 20.8 ms | 56.5 ms |
| All 20, after a while | 40.0 ms | 72.2 ms | 22.2 ms | 55.6 ms |
| Afterwards | 18.9 ms | 19.8 ms | 17.8 ms | 18.7 ms |

No page failed in either. The plan makes the difference where the disk is concerned: 95 of 100 pages came within 37 ms, and not 775. With all 20 at once, it was 72 ms, and not 798.

- **All 200 projects were ready** within one and a half minutes, and their sites within five. The panel's and the console's pages took 0.1 to 0.2 seconds with them.
- **At rest, 200 projects cost next to nothing**: 90 MB of memory in all, in a lab with 16 GB, and no processor time to speak of. PHP starts with a site's first visitor.
- **Certificates take their time.** The edge asks for about one a second, as authorities want it, and each site needs two: for its domain and for its preview. A visitor who comes to a site before its certificate is there waits for it. So whoever moves 200 sites here at once has the last one ready after some minutes.

**It found a fault that every server had.** Now and then, one page hung for 10 or 20 seconds, with nothing wrong anywhere. PHP ran with `pm = ondemand`, which ends the last idle process of a site after ten seconds. Whoever came in just that moment was not answered until the next visitor came. With 200 sites and a visit to each every nine seconds, that is no rare moment. PHP-FPM alone showed it 5 times in 1,177 pages. With one process that always waits, it was never in 3,143 (a fix of its own, for `main`).

**The spam filter ended with many projects.** Rspamd looks up the group of its socket when it starts, with room for 1024 bytes. The users of all projects stand on one line of `/etc/group`, and from some 60 projects on, that line is longer. The filter ran on, but could not start again. Now nothing has to be looked up: Rspamd runs in the group that its socket needs. The check now also starts all of the server's own programs again beside the 200 projects.

**The lists of senders of spam were asked too early.** They do not answer the big public resolvers, so the agent asks with the resolver that comes with the spam filter. If it asked while the filter was still being set up, it used the system's resolver instead. The lists were then silent, and it tried again only an hour later. It now waits until the filter has been set up, or could not be.

**An account without an address could spoil all certificates.** Whoever gives no email address has an account at Let's Encrypt without one, and Caddy keeps it in a folder called `default`. If that folder is there and empty, Caddy takes its name for an address, and the authority refuses it, at each start again. That came up when the check's own authority started anew. On a server it takes a full disk in the wrong moment. The edge removes such a folder when it starts.

**Two more faults** showed in the checks that ran meanwhile. On a server whose `/home` has a disk of its own, turning on disk quotas could end in a start without `/home` ([ADR-0031](0031-disk-quotas.md)). And the checks themselves were impatient in three places.

## Alternatives considered

- **Lower weights for busy projects.** The development plan has them for a noisy neighbour: whoever uses the processor for long gets a smaller part of it. Tried on the full server, with a fifth and a twentieth of the usual weight: the others' pages came no faster. The kernel gives a page that needs 15 milliseconds its turn at once, whatever the weight. What makes pages slow is the turn of others that is just on, and memory that has to be found.
- **More visitors in the check.** 80 a second on 40 sites changed nothing in peace. It would measure how fast the machine is, and not whether projects are apart.
- **A copy of a removed site's files**, so that nobody can change them in the 30 days. They are in the project's home, which its people may change, and in its backups.
- **Putting back single jobs, apps and database users.** They take a minute to enter again, and their secrets would have to be kept after somebody removed them.

## Consequences

- The check takes a machine of its own for about half an hour, on each system.
- A removed site's name is free at once, and so are its domains. If somebody uses them, the site cannot come back as it was, and the page says so.
- A setup file with `target: remote` cannot finish the setup, and says why. An installation that has it goes on without backups, as before, and Settings says so.
