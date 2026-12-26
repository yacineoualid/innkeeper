# 0040. Rules for sites, and a filter for attacks

- **Status**: Proposed (decided by the owner on 2026-12-25, accepted with its merge)
- **Date**: 2026-12-26

## Context

The eighth slice of the [P2 plan](../p2-plan.md). It has two halves.

**Rules.** Whoever moves a site has old addresses that must lead to the new ones, a folder that only some may see, or a page of their own for "not found". In a PHP site, `.htaccess` does that, for those who know it. For static sites and apps there is nothing. The edge sees each request before any site does, so it can do it for all, by a setting.

**A filter.** Most sites that are broken into fall to a hole in a plugin that somebody else closed weeks ago. A web application firewall knows what such attacks look like and refuses them. The free rules that most hosts use are the [OWASP Core Rule Set](https://coreruleset.org), and [Coraza](https://coraza.io) runs them in Go. The plan asked for one thing first: a number for what it costs.

### What the measurement showed

Coraza 3.9.0 with the Core Rule Set 4.25.0 at its first level, on one core of the machine that measured P1's edge ([`spikes/attack-filter`](../../spikes/attack-filter/README.md)):

| What a browser sends | Time of the processor | Refused |
|---|---|---|
| For a page of a shop, with its cookies | 3.7 ms | no |
| For a picture of that page | 3.4 ms | no |
| A comment | 7.4 ms | no |
| An article of 100 KB that is saved in WordPress | 620 ms | **yes** |
| An upload of 8 MB | 48 ms | no |
| An attack on the database | 3 ms | yes |

| Of the samples in the rules' own tests | First level | Strictest level |
|---|---|---|
| Attacks refused | 2,457 of 3,548 | 3,515 of 3,548 |
| Samples refused that show what is harmless | 101 of 813 | 505 of 813 |

1. **It costs more than all else that the edge does.** To pass a request on takes the edge a small part of a millisecond. To look at it takes the filter 3.
2. **Most of that is the cookies and other headers**: 3 ms with them, 0.5 without. They are the same for each picture of a page.
3. **It is slow with what people send**: about 6 ms for each KB. A saved article of 100 KB takes 0.6 seconds. So who sends large requests can keep a server busy, and the filter would be the hole.
4. **By itself it refuses what people do.** To save an article in WordPress looks like an attack. The rules' makers have a list of exceptions for WordPress, and with it saving works.
5. **It finds two attacks of three.** The stricter levels find the rest, and refuse most of what people do with it. They are for sites that somebody tunes every day.

## Decision

### Rules

1. **A site has rules, on a page of its own**: where paths lead, who may come in, headers, and pages for errors. They hold for each kind of site and all its names. The edge follows them, before the site sees the request, and within seconds of a change.
2. **Where paths lead.** `/old-page` can lead to `/new-page` or to an address elsewhere, and `/shop/*` with all below it. *For good* (search engines take the new address) or *for now*. Up to 200 for a site. A list from elsewhere can be pasted, one per line.
3. **Who may come in**, for the site or a path in it, in one of three ways:
   - **With a password**: up to 20 names, each with a password. For who does not know it, the site's program does not run at all.
   - **Only from these addresses**, such as an office's.
   - **Not from these addresses.**

   A path below one that is closed can be open to **everybody**, such as one that another service calls. A path is read as broadly as any site might read it: `//admin`, `/./admin`, `/%61dmin`, `/ADMIN` and `/admin;x` are `/admin`. What opens a path is read narrowly. Innkeeper's own checks and certificates are not concerned.
4. **Passwords are kept as hashes.** Ten wrong ones in five minutes stop an address, as with WordPress.
5. **Headers**: up to 20 that are set in each answer, or taken out of it. One click sets those that make a browser more careful. Headers that carry the connection cannot be set, nor cookies.
6. **Pages for errors**: a file of the site for *not found*, *not allowed* and *does not work*. The edge uses it for its own errors and Apache's, and never in place of what the site's program says itself.

### The filter for attacks

7. **Each site can have it, and none has it by itself.** There are three positions: *off*, *only tell* and *refuse*. **It begins with telling.** The page then lists what it would have refused, so one sees whether it was an attack or a customer.
8. **It is a program of its own beside the edge, `ik-filter`**, not a part of it. The edge has the keys of all sites' certificates, and answers for all sites. A library that takes strangers' text apart for milliseconds, or 60 times as long for some texts, does not belong into it. `ik-filter` runs as a user of its own, without the network, with at most half of the processors and 256 MB. The edge asks it over a socket.
9. **It looks only at what reaches a program**: not at files that the edge sends itself, nor at pages that it keeps.
10. **It looks at the headers once**, and remembers for ten minutes what it found. So a page costs a third, and its pictures a sixth. Path, query and body are looked at each time.
11. **It looks at the first 16 KB of a body**, takes forms, JSON and XML apart itself, and leaves the content of uploaded files out. That takes at most a tenth of a second. What comes after is not looked at, as with [AWS's filter](https://docs.aws.amazon.com/waf/latest/developerguide/waf-oversize-request-components.html), which reads the first 8 or 16 KB unless told otherwise.
12. **A project has two places in it.** Who floods one site waits, and gets "busy" after ten seconds. Nobody else's site waits.
13. **If `ik-filter` does not run, sites go on without it**, and after five minutes there is an alert, as with the filter for mail. A site that a missing filter would close is worse than the attack that comes in those five minutes.
14. **The rules are the Core Rule Set's, at its first level**, with its makers' exceptions where the site is a WordPress. Methods such as `PUT` and `DELETE` are allowed, as apps need them. Answers are not looked at. The rules come with Innkeeper's releases.
15. **"This was no attack"** beside an entry makes an exception: these rules, at this path, for this site. The entry says in plain words what it looked like, and from where it came. The last 200 of a site are kept, for a week, without what was sent.

### In the server checks

16. The rules and the filter on both systems, for a static site, a PHP site and an app: the ways round a password (`//`, `%2e`, another method, HTTP/1.0 without a host), attacks from the Core Rule Set's own tests against a real WordPress, the work of an editor in that WordPress with nothing refused, a flood of large requests while another site answers as fast as before, and a filter that was killed.

## Questions for the owner (decided as recommended, 2026-12-25)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **Is the filter on for new sites?** | (a) No: whoever wants it turns it on, and it begins with telling. (b) It tells for all, and refuses for none. (c) It refuses for new WordPress sites. | **(a)**. It costs processor time that is the project's, and each host has to answer for what it refuses. (c) once we know from real servers how often it is wrong. |
| Q2 | **What if it does not run, or has too much to do?** | (a) Not there: requests pass, with an alert. Too much from one project: that project waits. (b) Always refuse. (c) Always pass. | **(a)**. With (c), a flood would be the way round it. |
| Q3 | **Who may set rules?** | (a) Whoever may manage the project. (b) Only the staff. | **(a)**. They can do the same with `.htaccess` today. |

## Pull requests

Each on top of the one before.

1. This design, with the measurement.
2. **The filter**: `ik-filter`, its package and its unit. Nothing asks it yet.
3. **Rules, and the filter at the edge**: the contract, the store, the edge, the agent, exceptions, the list of what looked like an attack, and the page in the panel.
4. **Threat note, guide, the attacks in the server checks**, and the browser test.

## Not in this slice

- **Bans.** Who is refused often could be banned by [Guard](../security/threat-note-monitoring.md) on all servers. First we want to know how often the filter is wrong.
- **Stricter levels, and rules of one's own.** They need somebody who looks at them each day.
- **Limits on how many requests an address may send.** The edge has places for each project ([ADR-0035](0035-plans-and-a-fair-share.md)), and the network a limit on new connections.
- **Countries.** Lists of which address is in which country are out of date or cost money.

## Consequences

- One more program on each server, with the largest set of new libraries since the edge itself. It is kept apart from all secrets.
- A site with the filter needs about 1 ms more of the processor for each page, and 3 for the first of a visitor. A WordPress page needs 50.
- An older server does not know of the rules, and serves a site without them. The console offers its update ([ADR-0033](0033-updates-from-the-console.md)).
- Releases of the Core Rule Set have to be followed.

## Alternatives considered

- **In the edge**, as the plan had it. One process less, and one that all sites depend on.
- **In Apache, with ModSecurity.** It would see only PHP sites, and run in the processes that all of them share.
- **Our own small set of rules**: fast, and a promise that we could not keep.
- **A service in front**, such as Cloudflare. Whoever wants one can have it. It sees everything that visitors send.
