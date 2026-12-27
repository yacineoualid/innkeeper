# 0041. Harmful files, and advice

- **Status**: Proposed (decided by the owner on 2026-12-25, accepted with its merge)
- **Date**: 2026-12-26

## Context

The ninth slice of the [P2 plan](../p2-plan.md). It has two halves.

**Harmful files.** Whoever breaks into a site leaves something behind, so that they can come back: a small PHP file among the pictures, or three lines in a file of WordPress that nobody ever opens. The owner updates the plugin with the hole, and the site is broken into again a week later. The plan has two ways to find such files: compare WordPress with what its makers published, and [ClamAV](https://www.clamav.net) beside that.

**Advice.** Innkeeper knows a lot that nobody looks at: a site on a PHP that gets no more fixes, SSH that lets anybody guess passwords, a server that waits for a restart, a project without a backup. cPanel has its Security Advisor for that.

### What a trial showed

**ClamAV 1.4 with all its signatures**, on one core:

| | |
|---|---|
| Memory | 1,024 MiB, however little there is to look at |
| Time | 8.5 s to begin, and 50 s for a WordPress with 3,786 files and 172 MB |
| What it knows | 3,641,660 signatures. 3,328,912 are of Windows, 112 of PHP |
| What it found | The harmless file that all scanners know. **Neither of the two shortest back doors there are** (`<?php eval($_POST["x"]);` and one with a decoder in front) |

ClamAV is made for mail and for files that Windows runs. For sites it costs the most and finds the least.

**The makers' lists.** WordPress.org has a list of all files with their sums for each version of WordPress in each language, and for each version of each plugin that it has. For themes it has none, but the archive itself. Compared with them, any change to these files shows, whatever it is.

**Signs of our own.** What is left are files that nobody published: uploads, plugins that are sold elsewhere, a site's own code. Back doors in them have a few things in common: they run what a visitor sends, or what they first have to decode, or they hide the names of what they call. A reader that takes PHP apart as PHP does, and puts together what was cut into pieces, finds these. We let it read 37,456 files of 30 widely used plugins and six themes, all harmless. **It spoke up for two**, both of a library that writes `base64_decode` in pieces. It took 20 seconds.

Together, lists and signs found both back doors in a WordPress with four large plugins, and nothing else, in 1.2 seconds for 17,632 files. With nothing changed, it is 0.3.

**How often the signs are wrong** (added on 2026-12-27): of 29,545 files in 605 packages of PHP programs and libraries of Ubuntu 24.04, among them MediaWiki, phpMyAdmin, Roundcube and Symfony, three had a sign, and none of them rightly. One is in a library that every Laravel project has. A check with `assert()` was taken for running a text, and a variable of one function for another's of the same name. Both are mended, and none of the files has a sign now.

## Decision

### Finding them

1. **Each night, one project after the other**, a server looks through the homes. Somebody who does not want to wait has a button.
2. **What it reports**, by how sure it is:
   - **Changed**: a file of WordPress, a plugin or a theme is not as its makers published it.
   - **Added**: a program is in a folder of theirs that they did not put there. Themes that come with WordPress are compared with its own list.
   - **Out of place**: a program is among the uploads, where only pictures and documents belong.
   - **Looks harmful**: a file that has one of the signs, in whatever site. They are few and strict, as a list that is often wrong is one that nobody reads.
3. **The lists come from WordPress.org**, to the server, once for each version, and are kept for all its sites. WordPress.org hears which plugins are on a server. WordPress itself tells it that twice a day.
4. **A program of its own reads the files**, as with backups: a user of its own with the one right to read, a view of one home and nothing else, no network, one processor, 512 MB, after everything else on the server. It never runs what it reads, and asks nothing of the site's own code.
5. **It reads only what changed.** The kernel keeps when a file last changed, and no program of a project can set that back. So the first night takes minutes, and the others seconds.
6. **ClamAV is there for those who want it**, for the whole server, and off. It is offered from 4 GB of memory on. It looks at files that are new since the last night, and once a month at all. It finds programs for Windows that somebody put into a site for others to download.

### What then

7. **An alert** for whoever may manage the project, and for the staff. It ends when nothing is left on the list.
8. **"Set aside"** takes a file out of the project. The server keeps it for 90 days where nobody can run it, and puts it back if it was a mistake.
9. **"Put the original back"** for a file of WordPress, a plugin or a theme: from the makers' archive, with its sum checked.
10. **"This belongs here"** keeps a file off the list, until it changes.
11. **The page says what else there is to do**, as a file that is gone closes no hole: update everything, change the passwords, look for administrators that nobody knows, or put a backup back from before the day on which the first file came.
12. **Nothing is set aside by itself.** A wrong guess would break a site at night.

### Advice

13. **A page "Advice"** in the console, and a card in each project for its people. Each entry says what is not right, why that matters, and what to do, with the button or the page for it. It is worked out when somebody looks, from what Innkeeper knows anyway. Nothing is asked of the server for it but two new facts, once a day: how many updates of the system wait, and whether it waits for a restart.
14. **Three grades**: *now* (somebody can use it today), *soon*, and *better*. There are no points. A number of 87 says nothing about what to do.
15. **"Not for us"** puts an entry away, with a reason, for all staff, or for the project's people in a project. It comes back after a year, or when it gets worse. It is in the audit log.
16. **What it looks at** in this slice:
    - of a server: passwords for SSH, updates of the system that wait and whether they install themselves, a restart that waits, a new Innkeeper, the firewall, limits for disks where there are customers;
    - of Innkeeper: backups that are on the server alone, projects without a nightly backup, the recovery kit, alerts that reach nobody, staff with a single passkey;
    - of a project: PHP versions that get no more fixes, or none after the next six months; WordPress and plugins with updates, or that WordPress.org took away; harmful files; domains with mail without a rule about fakes (DMARC).

### In the server checks

17. On both systems: a WordPress with a changed file, an added one, a back door among the uploads and one in a theme; an original that comes back and works; one that is set aside and put back; and what the reading program can get at. Links and names that a project makes to lead it astray.

## Questions for the owner (decided as recommended, 2026-12-25)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **ClamAV?** | (a) Offered, and off. (b) Not at all. (c) On from 4 GB on. | **(a)**. The plan has it, and some need it for a contract. The trial shows that it is not what protects sites. |
| Q2 | **Does it take files away by itself?** | (a) No. (b) Those with a sign. | **(a)**, until we know from real servers how often the signs are wrong. |
| Q3 | **Is it on for all projects?** | (a) Yes, for all. (b) For those who turn it on. | **(a)**. It costs seconds of a night, and who needs it most would never turn it on. |

## Pull requests

Each on top of the one before.

1. This design.
2. **Harmful files**: the reader and its signs, the lists, the service, the nightly round, setting aside and putting back, the alert, the page, and ClamAV for servers that want it.
3. **Advice**: the two facts, what is looked at, and both pages.
4. **Threat note, server checks** and the browser test.

## Not in this slice

- **Known holes in plugins.** The free lists want an account, or forbid passing them on. A plugin with an update that waits is on the list either way.
- **Looking while files are written.** It costs all sites speed, and the plan has it after 1.0.
- **Mail.** Rspamd knows attachments that nobody should open. ClamAV beside it would need its gigabyte all day.
- **Files of container apps.** They bring their own programs, and have no path into the sites.

## Consequences

- A project with a million files keeps 8 MB of notes about them on the server.
- The signs have to be kept up with what intruders do. Each new one is tried on the same harmless files first.
- What was changed on purpose in a plugin shows up once. That is worth knowing, as the next update takes it away.

## Alternatives considered

- **YARA rules from elsewhere.** The free ones for PHP are old, find names of shells of 2012, and need a library in C that takes hostile files apart.
- **WP-CLI's own check of sums.** It runs as the project, in PHP that the project can change, so an intruder decides what it says.
- **A service that scans from outside.** It sees what visitors see, and no file.
