# 0032. Fast sites: compression and a page cache in the edge

- **Status**: Proposed (its three questions were decided by the owner on 2026-12-24, all as recommended; merging it accepts it)
- **Date**: 2026-12-24

## Context

Slice 13 of the [P1 plan](../p1-plan.md) is "NGINX with PHP": a second web server beside Apache, chosen for each site, as the faster one (decision D4, and Q5 of ADR-0027). Before building it, Claude measured what it would bring, with a real WordPress and the real edge ([the spike](../../spikes/fast-sites/README.md)).

| A WordPress home page, through the edge | A second | Median |
|---|---|---|
| Apache, as today | 52 | 306 ms |
| NGINX | 48 | 323 ms |
| NGINX with its page cache | 2,391 | 6.5 ms |
| The same bytes from the edge's own hand | 51,449 | 1.1 ms |

What shapes the design:

- **NGINX does not make PHP sites faster.** PHP does the work, and the web server next to nothing. What makes them faster is not to run PHP for each visitor.
- **A page cache belongs in the edge.** Every visitor comes through it. There it serves PHP sites, web apps and containers alike, without a second web server. The big plan has it there too ([§7.4](../02-development-plan.md)).
- **The edge compresses nothing today.** Apache does it for PHP sites. A static site, a web app or a container that does not compress by itself sends a style sheet at seven times its size. On a phone's connection that costs more than anything in the table.
- **A cache can do harm.** One that keeps what was meant for one person shows it to others. One that is filled with a trick request shows that to all. Speed is worth neither.
- **NGINX would cost much**: its own configuration, rewrite rules for each kind of app, logs, SELinux rules, the one-time sign-in to WordPress, the page while a site is put back, and the attacks of ADR-0017, all a second time and for as long as Innkeeper lives.

## Decision

1. **No second web server** (Q1). Apache stays the one for PHP sites. NGINX comes if a need shows that Apache cannot meet. An app that brings its own NGINX runs as a container today.

### Compression

2. **The edge compresses text for every site**: HTML, CSS, JavaScript, JSON, SVG and the like, from 1 KiB on, with Zstandard or gzip as the browser asks. It uses Caddy's own module. It leaves alone what is compressed already, and streams such as server-sent events. There is nothing to set.

### The page cache

3. **It is turned on for a site**, on the site's page (Q2). It is for PHP sites, and for sites of web apps and containers. A page is kept for a minute unless somebody chooses 10 seconds, 10 minutes or an hour.
4. **It keeps only what is the same for everybody.** An answer is kept only if all of this is true:
   - it answers a `GET` with 200, and is whole, at most 2 MiB;
   - the request had no `Authorization`, and no cookie but those of a short list of statistics tools, which sites do not read on the server;
   - the answer sets no cookie, and its `Cache-Control` has none of `private`, `no-store` and `no-cache`;
   - it varies by nothing but compression, or cookies, of which the request had none (`Vary`);
   - it is a page or what pages are made of: HTML, CSS, JavaScript, SVG or XML. Other text and data, such as JSON, is kept only if the site itself says for how long. Images and films come from the site.

   So whoever is signed in, has something in a basket or has left a comment gets their pages from the site itself, always. What a site says of its answers holds: a shorter time in `Cache-Control` counts.
5. **Nobody can fill it with a trick.** The request that fills the cache is the edge's own, and comes from an address that nobody has (`192.0.2.1`). It has the site's address, and of the visitor's headers only whether it is a phone. A header that a site reads and the cache does not know (*cache poisoning*) never gets there. Parameters that only track people, such as `utm_source` and `fbclid`, are left out of the address.

   The first who asks for an address gets the site's answer to their own request. Only if that can be kept does the edge ask for itself, when the next one comes. So links that work once are not used up, and a search engine that reads every page once costs the site nothing more.

   The other way round, a request that says something of its own goes to the site: one with a header that browsers do not send with every page, such as those of scripts that ask for a part of a page or for data.
6. **PHP runs once for each page and minute.** Of a hundred visitors who ask for a page at the same moment, one request goes to the site and the others wait for its answer. A page that is asked for in the last fifth of its time is fetched anew behind the visitor's back. So nobody waits, and no page is shown after its time.
7. **When the site fails, visitors get the last page that worked**, for up to an hour (Q3). The check of the site (ADR-0029) passes the cache by, so the alert comes all the same.
8. **It empties by itself when something changes.**
   - WordPress says so when something is published, edited or commented, or its look changes. For that, a small plugin of Innkeeper's is put in place with the cache, and goes with it. The edge takes the word only from a program of the site's own project, on the server itself, and asks the kernel whose program it is. So there is no secret that could get out.
   - Innkeeper says so after an update, an undo, a restore, a build or a restart that it did. It then empties the cache for all of the project's sites.
   - There is a button, and the time that a page is kept bounds what is missed.
9. **It lives in memory**, with the pages compressed once. It has a twentieth of the server's memory, from 32 to 512 MiB, and one project at most a quarter of that. The pages that nobody asked for the longest go first. It starts empty after a restart of the edge.
10. **People see what it does**: the share of answers from the cache with the site's numbers, once there are any, and a header `Innkeeper-Cache: hit`, `miss`, `pass` or `stale` on each answer.
11. **It is Innkeeper's own code**, some hundreds of lines in the edge. The one ready-made for Caddy, [Souin](https://github.com/darkweak/souin), is far more general, with stores of many kinds behind it. The rules above are the point of this design, and they are few.

### In the server checks

12. With a WordPress of the exit check: a visitor's second page comes from the cache; somebody signed in, a form and a basket's cookie pass it by; a post that is published shows at once; the site fails, and the page is still there, while Innkeeper's own check sees it. The attacks: headers that poison, and another project that empties the cache. What only takes time or memory is in the cache's own tests: many visitors at once, an hour of a site that fails, and one project that fills the memory.

**Not in this slice**: a cache on disk; a store for WordPress's own objects, such as Valkey, which helps shops and people who are signed in; caching at addresses that the owner lists though they set cookies; pictures made smaller; and the other features of the edge in the plan, such as headers and rewrites of one's own.

## Pull requests

1. This design, with the measurements.
2. Compression, for every site.
3. The cache in the edge, its settings and its button, and what empties it from Innkeeper's side.
4. WordPress empties it, the numbers, the threat note, the guide, and the server checks.

## Questions for the owner

Decided on 2026-12-24, all as recommended.

| # | Question | Recommendation |
|---|---|---|
| Q1 | **What should slice 13 be?** (a) Compression and a page cache in the edge, for PHP sites, web apps and containers, and no NGINX. (b) NGINX as a second web server for PHP sites, with its own page cache. (c) Both. | **(a)**. NGINX makes no PHP page faster. The cache does, by a factor of 50 to 1,000, and in the edge it serves every kind of site with one set of rules to keep safe. (b) would be about as much work, for PHP sites only. |
| Q2 | **Is the page cache on for a new site?** (a) Off, and turned on for a site with one switch. (b) On for a WordPress from the catalogue, off for the rest. | **(a)** to begin with. The rules are strict, but plugins do unexpected things, and a page that is a minute old surprises people who did not ask for it. Once it has proved itself, (b) is a small change. |
| Q3 | **When a site fails, may visitors get the last page that worked?** (a) Yes, for up to an hour, on sites with the cache on. (b) No, they see the error. | **(a)**. A restart of the database or a broken update then goes unnoticed by most visitors. The alert comes all the same. |

## Alternatives considered

- **NGINX with its page cache**: measured above. It has to compress a kept page for each visitor, knows no way to empty by address in the free version, and is for PHP sites only.
- **The edge speaks to PHP itself**, without Apache. It would save a step that costs nothing, lose `.htaccess`, and let the one program that faces the internet choose what PHP runs as any project.
- **Apache's own cache** (`mod_cache`). It keeps files on disk, and `.htaccess` files could steer it.
- **A plugin for WordPress that writes pages to files.** Many sites have one, and it goes on working. It is for WordPress only, and PHP or `.htaccess` rules stay in the way.
- **A CDN in front.** Good for visitors far away, and possible at any time. It is another company that reads all the traffic.

## Consequences

- Decision D4 changes: P1 ships with one web server for PHP. The plan's *NGINX + PHP* profile waits for a need.
- The edge gets memory of its own for pages, and work of its own in fetching them. Its threat note grows.
- A site's owner can see a page that is up to a minute old. What is in the panel says so.
- A site that answers by the visitor's language or country, and does not say so (`Vary`), shows everybody the same with the cache on. The guide says to leave it off there.
- The site's own log has only the requests that reach it.
