# 0033. Updates from the console

- **Status**: Proposed (decided by the owner on 2026-12-25, accepted with its merge)
- **Date**: 2026-12-25

## Context

The first slice of the [P2 plan](../p2-plan.md): the console tells of a new release of Innkeeper, installs it, and goes back if that fails. Today people hear of a release only if they watch the repository on GitHub, and an update means the command line. An alpha has many releases, and security fixes must reach people.

What exists:

- **The installer updates.** Run again, `install.sh` puts a newer version over the older one and keeps the data. The server checks try it from the last release (ADR-0030, decision 13).
- **Releases are signed** (ADR-0015): one signature of the release workflow over `SHA256SUMS`, with no key that anybody has to keep. The installer checks it only where `cosign` 3 is installed. Neither Ubuntu nor AlmaLinux has a package of it, so hardly anybody checks.
- **The database is copied before it changes** (ADR-0028), and Innkeeper backs itself up to the place for backups.
- **The agent is root and answers requests** (ADR-0022). The control plane is an ordinary user in a sandbox and cannot install anything.

A [spike](../../spikes/updates/README.md) measured what was not known. On both systems an update takes 5 to 10 seconds, sites are away for 0.07 seconds, and one can go back. It also found a fault, which is mended in the first release: an older version ran on a newer database, and its restarts pushed out the copy with which one goes back.

## Decision

### Hearing of a release

1. **The control plane asks GitHub once a day** which releases there are, and when somebody chooses *Look now*. The question has nothing in it but the server's address, as every connection does: no version, no name, no number. It can be turned off in Settings (Q2).
2. **Who hears of what follows from what runs.** A stable version hears of newer stable ones. A pre-release, such as `v0.2.0-alpha.1`, hears of newer pre-releases too. There is nothing to set.
3. **A release says whether it mends a security problem.** Each release gets one more file, `release.json`: its version, its date, the oldest version from which it can be installed, and one sentence for each security problem that it mends. The release workflow writes it from the commits that have a line `Security: …`. It is among the signed files.
4. **The console shows it** on the first page and on a page *Updates*, with the release's notes as plain text and a link. A release with a security fix is an alert too, so the emails about alerts tell of it.

### Installing it

5. **A small program of its own does it: `ik-update`**, which comes with the agent, as root, in a systemd unit of its own. The agent and the control plane are both restarted by an update, so neither can carry it out. The agent starts it when the control plane asks, and tells the control plane how far it is.
6. **The only thing that it takes is a version number.** No address, no file, no option. It loads that release from Innkeeper's repository, and takes only a version that is newer than what runs. So somebody who has taken over the control plane can bring a server a real release, and nothing else.
7. **The signature is always checked**, with Sigstore's own library built in (Q3). It must be of this repository's release workflow, for exactly that version. Then `SHA256SUMS` is trusted, and by it the packages, `release.json` and the installer. There is no switch to go on without. The installer uses the same program where it is there, so that updates by command line are checked from then on too.
8. **The steps.** Until step 4 nothing has changed, and what goes wrong only ends the update.

   | | Step | Ends it, if |
   |---|---|---|
   | 1 | **Look**: room on the disk, the version, that no backup, restore or package manager is at work | one of them is not so |
   | 2 | **Load** the new release, and the one that runs now for the way back, and check both | a signature or a checksum is wrong |
   | 3 | **Back up** Innkeeper itself to the place for backups, if there is one | it fails; one can choose to go on without |
   | 4 | **Install**, by the new release's own installer: the way that the command line takes, and that the checks have tried | → step 6 |
   | 5 | **Look again**, for up to 2 minutes: the control plane and the agent run in the new version, the panel answers, and every site that answered before does so again | → step 6 |
   | 6 | **Go back**: the packages of before, and the copy of the database from before | it says what to do by hand, and leaves all as it is |

9. **Nobody changes anything meanwhile.** From step 4 until the end, methods that change something answer that Innkeeper is being updated. What was changed in those seconds would be lost when going back.
10. **Sites run on.** The edge is started anew once, not twice as today: the installer leaves it alone if the package has just done it.
11. **Who may**: those who manage servers (`nodes.manage`), with a passkey used within the last 10 minutes. Start, end and the way back are in the audit log.
12. **The page stays through the restart.** It shows the steps, waits while the panel is away, and then loads itself anew, as its programs are of the old version. Other open tabs say that there is a new version, and offer to load it.

### More than one server

13. **The main server first, then the others one by one**, each by its own `ik-update`, which checks the signature itself. If one goes back, the rest wait. The control plane works with agents of the version before (ADR-0004), so there is no hurry between them.

### By themselves

14. **No update without a click, for now** (Q1). An alpha's update may change how something works, and a person should be there. The alert and the email say when one matters.

## Questions for the owner (decided as recommended, 2026-12-25)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **Should updates install themselves?** (decision 14) | (a) Never, for now: a click each time. (b) Those with security fixes, at night; the others by a click. (c) All, at night | **(a)**. Going back is new and must first prove itself on other people's servers. Once some releases have gone this way without trouble, (b) becomes a switch, and later the default |
| Q2 | **Should Innkeeper ask GitHub every day?** (decision 1) | (a) Yes, and it can be turned off. (b) Only once somebody turns it on | **(a)**. Who does not know of (b) never hears of a security fix. GitHub learns an address that it knows from the installation anyway |
| Q3 | **How is a signature checked on the servers?** (decision 7) | (a) With Sigstore's library in the small program: 5 MB more to download, and 66 modules of others in it, which run only during an update. (b) With a key of our own: a few lines of code, but somebody must keep the key for years, and whoever steals it can sign. (c) With `cosign`, loaded when needed: 105 MB | **(a)**. It keeps what ADR-0015 decided, that nobody holds a key that can be stolen |

## Pull requests

This is three pull requests, not one as the plan had it.

1. **Hearing of a release**: `release.json` in the release workflow, the daily look, the page and the alert.
2. **`ik-update`**: the signature, the steps, going back, the agent's request; the installer checks signatures with it and starts the edge once.
3. **The button**, the page through a restart, the other servers, the threat note, the guide, and the server checks: an update through the console, one whose control plane does not start and that goes back, one with a forged signature and one to an older version, which are refused.

The first update from `v0.1` to `v0.2.0-alpha.1` is still by command line, as the program comes with the latter.

### Not in this slice

- **Packages of the system** and of others, such as PHP and MariaDB.
- **Release channels** (plan §7.26): long-term support and nightly builds.
- **Repositories for apt and dnf**, which wait for the project's domain (D2 of the P1 plan).
- **A time window** in which updates may run: it belongs to Q1's (b).

## As it was built

- **Decision 1**: the switch is on the page *Updates*, not in Settings: that is where one looks for it. The first question comes one to ten minutes after the first start, so that installations do not all ask at once.
- **Decision 3**: `release.json` names every security fix up to its release, each with the first version that has it. Installations skip releases, and so need to ask for the newest one only. It has the changes too: the console shows these, sorted, instead of GitHub's text of the release.
- **Decision 4**: the email is one of its own, once for a release and then once a week, not one about alerts. Those say that something is broken and tell when it is over, which fits neither.
- **Decision 6**: a mirror, and the keys of another Sigstore, are set in `/etc/innkeeper/update.json`, which must be root's. Tests use it. The keys of Sigstore that are built in are of 2026-12-25; if they do not fit, `ik-update` gets those of the day.
- **Decision 8**: the backup of Innkeeper itself comes first, before step 1, as it is the control plane that makes it. In step 2 the new release's installer also makes its own checks (`--check`), so that what it would refuse ends the update before anything is changed. In step 5 Innkeeper has to run for ten seconds before the sites are asked, for the agent to apply what the new version does in another way.
- **Decision 9**: a file on the main server says that it changes, not the database, so that it holds for the control plane of either version. Signing in and out works, and so does confirming with a passkey.
- **Decision 12**: every answer to people who are signed in names the version. By it the page *Updates* loads itself anew, and other tabs offer to.
- **Decision 13**: a server that refuses, such as one without room, does not hold up the others: nothing was changed there. One that goes back does.
- **An update that was cut off** goes on: the agent looks once a minute. Before step 4 it begins anew; in step 4 it goes back, as nobody knows how much was installed; in step 5 it looks again.
- **Which copy of the database** one goes back to matters. A new version that fails half-way through changing the database starts again every few seconds and copied it each time, so the good copy was soon pushed out. Of each version of the database one copy stays now, and `ik-update` takes the oldest version of those since the update began.

## Consequences

- One click and some ten seconds bring a server to the newest version, and it gets there only by a release that this repository's workflow has signed.
- `ik-update` depends on Sigstore's public keys. It has them built in, and gets newer ones the way that Sigstore gives them out, which starts from what is built in. If Sigstore changed all of them at once, an old server would have to update by command line.
- A release must be able to go back to the one before: the older version refuses a newer database, and the copy is there. A release whose installation changes something else on a server that cannot be undone must say so in `release.json`, by the oldest version that it takes.
- GitHub must answer for an update, as for an installation.
- Tests need signed releases. `ik-update` reads another place and other keys from a file that only root can write. The server checks use it, with an authority of their own.

## Alternatives considered

- **The agent does it itself.** It is restarted in the middle, and would carry 41 more modules of others all the time, as root.
- **Unattended upgrades of the system** (`unattended-upgrades`, `dnf-automatic`). They need package repositories, and know nothing of a backup before, of a look afterwards, or of the way back.
- **The control plane loads the files and hands them to the agent.** Then whoever takes over the control plane could try to hand over others. The agent's side loads and checks for itself.
- **Two versions beside each other, and a switch between them.** Nicer for the way back, but the packages of the system own the files, and the database is one.
