# 0089. Known holes in WordPress sites: a list that each installation compares by itself

- **Status**: Accepted (2027-01-02), with the three questions decided as recommended
- **Date**: 2027-01-02

## Context

Somebody finds a hole in a plugin, its makers close it, and the world is told. From then on, programs look for sites that still have it. Whoever looks after a site does not hear of it, or hears of it among thirty updates that could as well wait until Monday.

Innkeeper knows which WordPress, plugins and themes each site has: the [nightly look at the files](0041-harmful-files-and-advice.md) reads them, without running any code of the site. It does not know which of those versions have a hole. ADR-0041 left that out, as the best three lists may not be passed on, or want a contract. The [plan of P6](../p6-plan.md#decisions) (D8) decided on the public CVE list instead, where those three firms enter what they find. Its [terms](https://spdx.org/licenses/cve-tou.html) allow to copy and change it.

We looked at how good it is on 2027-01-02, with all of its 457,000 entries:

| | |
|---|---|
| Holes in plugins and themes by Patchstack, Wordfence and WPScan | 43,639 |
| of these, from 2026 | 14,220 |
| Where the plugin's folder is named, or one link or title leads to it | 91% |
| Where only the title is known | 9% |
| With points for how bad it is, and who can use it | 95% |
| From the day that Wordfence tells of a hole until it is in the list | 12.6 hours in the middle, 97% within 37 |
| All of it, as one small packed file | 600 KB |

Then we compared the 2,000 most used plugins, each in its newest version, which should have hardly any. Of 12,062 holes in them, 57 seemed open. Most were a mix-up of a free plugin with its paid edition, which counts its versions differently. What was left is real: there is no update for them yet.

A site with 20 common plugins would have had, in 2026:

| Holes that … | Each year, in the middle |
|---|---|
| anybody on the Internet can use, and that are bad | 11 |
| need an account, or somebody who clicks on a link | 70 |
| only administrators can use, or that do little | 19 |

## Decision

### The list

1. **A workflow of this repository makes the list**, every three hours, from the CVE list and WordPress.org's names. Nobody has to do anything for it, and no server of ours is in it. It has for each plugin and theme its newest version at WordPress.org, and for each hole: the hole's number, the versions that have it, who can use it, what they can do with it, and its points. Besides, it has which versions of WordPress itself have no known hole, as WordPress.org says.
2. **It is made by a program in the repository** (`internal/holes/maker`), so that everybody can make the same list themselves. It reads; it does not ask a language model or guess from text. What it cannot give to one plugin, it gives to the title.
3. **A hole in a version that the plugin never had is another product's.** The program asks WordPress.org for the newest version. If a hole ends above it, it is one of a paid edition, and goes to the title. That was nearly every false alarm.
4. **It is signed as releases are** ([ADR-0015](0015-releases-and-supply-chain.md)): with the workflow's own identity, and no key that somebody would have to keep. It lies on a branch of its own, `lists`, which holds the newest one only.
5. **An installation loads the whole list** every three hours, if it has changed, and **compares by itself**. So nobody learns which plugins its sites have. `ik-update` checks the signature, as it alone has the library for that. A list that is not signed, or older than the one that is there, is not used. This can be turned off, together with the question for new releases.
6. **If we stopped making it**, each installation would go on with the last one. The console says from when it is, and after three days that it is old.

### What a site has of it

7. **Who can use it decides**, and not the number of points alone. There are the three grades of ADR-0041:
   - **Now**: anybody can use it, without an account and without a click of somebody else's, and it is bad (7 points of 10 or more). Or it is known that it is being used. In a shop, where each customer gets an account, a bad one that needs an account counts here, too.
   - **Soon**: it needs an account, or somebody who clicks on a link.
   - **Better**: only administrators can use it, or it does little.
8. **It is said in plain words**: *Anybody can read the database*, *Whoever has an account can make themselves an administrator*. The CVE number and its page are there for those who want them.
9. **All holes of a plugin are one entry**, as one update closes them. It says whether there is an update that closes them all, and which.
10. **The comparison is made anew** when the list changes, after each nightly look, and after each update, so that what was closed is gone from the page at once. A plugin that somebody puts in by day is seen at night.

### What follows

11. **An email at once** to those who look after the site, for grade *now*: one for all sites and plugins, and for each hole once. All others are on the site's page, and among what needs somebody if an update would close them. If one of those is still open after two weeks, a weekly email says so.
12. **The host sees all in the console**: *12 sites have a hole that anybody can use*, with the list. The host gets no email for each, as with 300 sites that would be ten a day (question 2).
13. **One click closes it**: the update, tried on a copy first as in [ADR-0088](0088-updates-that-are-tried-first.md).
14. **Or it is closed by itself, within the hour**, for grade *now*, at any time of day, tried first. Whoever looks after a site can turn this on for it. And the host can turn it on for all sites on their servers (question 1). The nightly updates of ADR-0088 close the others.
15. **If no update closes it**, the page says so, and offers to turn the plugin off until there is one. That has the way back of any other change. Nothing is turned off by itself.
16. **If the update makes the site worse**, it stays out, and what needs somebody says both: the hole that is open, and what the update breaks. They can update all the same, or turn the plugin off.

### All sites in one list

17. **One page shows all WordPress sites** of whoever looks: the host's in the console, a reseller's and a customer's in the panel. Each with its version, its updates and its holes, the worst first. It can show one plugin alone: *who has it, and in which version*.
18. **Update all of them with one click**: one site after the other on each server, each tried first. This is what slice 2 left for this one.

## Questions for the owner (decided as recommended, 2027-01-02)

1. **Who has holes closed by themselves?** (a) Whoever turns it on for a site, and all sites of a server if the host turns that on. The first email offers it. (b) All sites from the start, for holes that anybody can use. — **(a)** for now, as with the updates at night. A hole that is used within hours speaks for (b). But it changes sites by day, and should have proven itself first.
2. **Does the host get an email, too?** (a) No: the site's people do, and the console shows the host all of it. (b) Yes, one each day with what is new. — **(a)**. Who wants to hear of it finds it in the console each morning under what needs them.
3. **Wordfence's own list, for hosts who have a key?** The plan has it as an extra. (a) Not now. (b) Now. — **(a)**. Their entries are in the CVE list, half a day later. It would be a second way with other rules, for a gain that nobody has asked for.

## Consequences

- A scheduled workflow may write to the branch `lists`, and nothing else there is signed. It only runs once it is in `main`. Until then, installations find no list, and say so.
- GitHub stops scheduled workflows in a repository where nothing has happened for 60 days.
- Each installation loads up to 5 MB a day.
- **Paid plugins and themes are known less well.** Many entries have only a title, and the installed plugin may call itself something else. The guide says that a page without holes is no promise.
- **A list of holes is of use to an intruder.** All of it is public. Which site has which is for its own people and the host, as with the other advice.
- The list names the CVE Program and its terms, as those ask for.

## Alternatives considered

- **Each installation reads the CVE list itself.** It needs nothing of ours, but 380 MB at first, and each would have to find out which plugin is meant.
- **Asking a service about each plugin**, as others do. It is less to build. But the service learns which host has which plugins, and it can end, or cost something, from one day to the next.
- **Only saying which updates wait**, as today. It is true that updating everything closes most holes. But whoever gets thirty updates a month does not see the one that cannot wait.
- **Points alone** (CVSS). A hole with 8.8 points that only an author can use is no danger to a site with one author. Somebody who gets 70 alarms a year stops reading them.
- **Shielding a hole until the update**, with a rule in the filter. That is what Patchstack sells, and there is no free source for such rules. The [filter for attacks](../admin/site-rules.md) catches the usual ones.
