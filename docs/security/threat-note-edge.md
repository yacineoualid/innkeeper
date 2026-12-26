# Threat note: the edge

This note covers `innkeeper-edge`, which ends TLS for every site on a server and routes its requests ([ADR-0006](../adr/0006-edge.md)). It is listed for the external security audit. This note covers the service itself, as P1's first pull request ships it; the sites it serves are in the threat notes on [web files](threat-note-web-files.md), [PHP sites](threat-note-php-sites.md) and [web apps](threat-note-processes.md).

## Assets

- **Certificates and their private keys**, and the ACME account's key.
- **The routing table**: which host goes to which backend.
- **Availability**: every site on the server depends on the edge.
- **The CA's rate limits**: hitting them stops new certificates for every site for hours.
- **Sites that are closed to visitors**, such as a new app whose first visitor becomes its administrator ([ADR-0027](../adr/0027-app-catalogue-and-wordpress.md), decision 4).

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| Someone gets a certificate for any name pointed at the server, using up the CA's limits or issuing for names that are not sites | On-demand issuance is allowed only for hosts in the routing table (`tls.permission.innkeeper`); any other name gets no certificate and no answer | `TestEdge` ("unknown.test"); the server checks, with Pebble as the CA |
| A local user changes the routing table, to send a site's visitors elsewhere | The control API listens only on a Unix socket, mode 0600, in a runtime directory of mode 0700 owned by `innkeeper-edge`; only that user and root can reach it. The saved table is mode 0600 in a state directory of mode 0700 | `TestState`; the unit's `RuntimeDirectoryMode` and `StateDirectoryMode` |
| A bad table, sent by mistake, takes every site down or is kept after a restart | The control API checks a table (hosts, backends, no repeats) before taking it, and saves it before using it; a table that cannot be saved is refused. A saved table that does not pass the same checks stops the edge at start rather than serve a wrong table | `TestControlAPI`, `TestState` |
| A site's files lead the edge to another account's files: a link, `..`, a link swapped in during a request, or a FIFO that blocks it | Files are opened with `internal/webfs`: one `openat2` with `RESOLVE_BENEATH`, no magic links, no crossing into another mount, and `O_NONBLOCK`; only regular files and directories are served (ADR-0017). Accounts cannot make FIFOs anyway (the `mknod` filter) | `TestServeStatic`; `internal/webfs` tests; the static-file spike |
| The edge reads more of the homes than the sites | It reads homes read-only (`ProtectHome=read-only`), through the `innkeeper-web` group: homes are `0710` and only `sites/<site>/public` gives the group read access. Dot-files such as `.env` or `.git` in a document root are not served | `TestSiteReconciler`; `account.sh` (home mode and group) |
| The agent, as root, is led by a link the account planted to change files outside the home | The site reconciler opens each directory of `sites/<site>/public` with `O_NOFOLLOW` and changes owners and modes on the open directories | `TestSiteReconciler` ("a link the account planted") |
| A flaw in the edge leads to the rest of the server | It runs as its own user, with only `CAP_NET_BIND_SERVICE`, `NoNewPrivileges`, a read-only system, no access to homes, its own `/tmp`, no device files, and a system call filter (`innkeeper-edge.service`) | The server checks' `systemd-analyze security` row |
| A site under cutover holds requests for ever | A held request waits at most 5 seconds, then gets 503 with `Retry-After` | `TestTable`; the edge spike |
| An ACME account without an email breaks when two certificates are asked for at once (found by the edge spike) | Without an email, the edge issues nothing, says so in its log, and its object on the server is *Degraded* (`NoContactEmail`) | `TestCaddyConfigRefuses`, `TestEdgeReconciler` |
| A local user changes the edge's settings, to take over its ACME account or stop issuance | The settings come through the same socket as the table, so the same permissions apply. They are checked (an email address, nothing else) before they are saved, and saved before they are used; settings Caddy refuses are not kept. A saved file that does not pass the checks stops the edge at start | `TestSettings` |
| Changing the settings drops the sites' connections | The edge reloads Caddy in place: listeners, certificates, the routing table and the control API outlive the reload, and requests in progress get 10 seconds | `TestEdge` (a site answers after new settings) |
| Another site finds a secret in a page from the length of its compressed answers, with thousands of guesses in the address (BREACH) | An answer to what another site, or a neighbour under the same domain, made a browser ask for is not compressed if the request has a cookie, and the site is asked for a plain one too. A link that somebody follows themselves is compressed: an attack takes thousands. It leans on `Sec-Fetch-Site`, which browsers since 2023 send | `TestCompression` |
| Compressing keeps the server busy | Zstandard and gzip at their usual levels, in small windows, streamed. A style sheet of 143 KB takes the edge some 0.6 ms of a processor; Apache took more for the same before ([the spike](../../spikes/fast-sites/README.md)) | The spike |

### Sites closed to visitors

| Threat | Mitigation | Test |
|---|---|---|
| Someone takes over a new app before its owner has set it up | A catalogue app's site is closed in the same transaction that makes it. The edge answers every path, method and path route with a page of its own unless the browser has the key: 32 random bytes, compared by hash in constant time | `TestClosedSite`, `TestCatalogAppStartsClosed`; `container.sh catalogue` |
| Someone goes around the edge, from another project on the server | The firewall lets only root, the edge and the project itself connect to an app's port, and only root and the edge to Apache's ([web apps](threat-note-processes.md#the-ports), [PHP sites](threat-note-php-sites.md)) | `process.sh process-attacks`, `container.sh container-attacks`, `site.sh webstack` |
| The key is read on the way: in a log, a referrer, the browser's history, or by the app | It is after the address's `#`, which browsers do not send, and the page removes it from the address first. It then travels in the body of one request and in a cookie that scripts cannot read. The edge takes that cookie out of every request before the app gets it. The page loads nothing and sends no referrer | `TestClosedSite`, `TestDropKey`; `container.sh catalogue` (not in the server's files or journal) |
| The key is read on the server, or in the control plane's database | The routing table and the desired state have its SHA-256. The control plane keeps the key sealed, bound to its site, and forgets it when the site opens or goes | `TestSiteLock` |
| The panel is made to send the key to another host | The address is one of the site's own domains, checked by the control plane, and never an alias that redirects | `TestSiteLock` |
| A link to the page sends a visitor elsewhere, or runs a script on the site | The page goes only to an address of the same site, and only once the edge has taken the key. Its policy allows its own script and style, by hash, and no frame | `TestClosedSite`; the browser test |
| Another site on the same parent domain sets the cookie, or uses it | The cookie's name starts with `__Host-`, so browsers take it from the site itself only, over HTTPS. It is `HttpOnly` and `SameSite=Lax` | `TestClosedSite` |
| An older edge does not know closed sites, and serves one | The edge refuses a table with a field that it does not know, and the site shows the error | `TestClosedSite` |

### Rules of a site

The edge follows a site's rules before the site sees a request ([ADR-0040](../adr/0040-rules-for-sites-and-a-filter-for-attacks.md)).

| Threat | Mitigation | Test |
|---|---|---|
| Somebody goes round a password or a list of addresses by writing the path in another way | It is read as broadly as any program behind might: decoded, without dots and double slashes, in small letters, without what comes after a semicolon, and with `\` for `/`. A path that is open to everybody below a closed one is read to the letter. Headers that some frameworks take a path from are taken out | `TestFor`, `TestSiteRules` (`edge`); `rules.sh rules-visits` |
| They go round it by another method, by a name of the site that has no rules, by the preview, or past the edge | The rules hold for each method and for all names. The firewall keeps other projects from the app's port and from Apache's | `TestSiteRules`; `rules-visits`, `process.sh process-attacks` |
| A program of another project comes over loopback, as Innkeeper's own checks do | The edge asks the kernel whose program is at the other end. Only root's passes the rules | `TestIsServer`; `rules-visits` |
| Passwords are guessed, or read | Ten wrong ones in five minutes stop an address. They are bcrypt hashes in the database, the desired state and the edge's table, which only root and the edge read, and the panel does not show them. The site gets no password | `TestSiteRules` (`edge`, `hosting`); `rules-visits` |
| Hashing passwords keeps the server busy | Half of the processors at most hash at once, others wait for 5 seconds. One that was right is known for ten minutes, by a keyed hash in memory | `TestPasswordsKept` |
| A redirect leads visitors elsewhere, or puts a header into the answer | Where it leads is written by whoever manages the site. What a visitor adds is escaped and comes after the host that is written there. Addresses with a line break, a user name or another scheme are refused, and so is a circle | `TestLead`, `TestClean` |
| A header ends the connection's safety, or takes over sessions | Headers that carry the connection, and cookies, cannot be set | `TestClean` |
| A page for errors shows a file that is not the site's, or gets something into Apache's settings | It is opened as the files of a static site are. Its name has letters, digits, hyphens and dots alone | `TestClean`, `TestErrorPages` |

### The filter for attacks

| Threat | Mitigation | Test |
|---|---|---|
| A hole in the filter, which takes apart what strangers send, opens the server | It is not in the edge, which has all certificates' keys, but in `ik-filter`: a user of its own, without the network, that sees no home, no settings and no sockets, and can write to one folder | `rules.sh rules-refused`; `innkeeper-filter.service` |
| Somebody keeps it busy, so that no site answers | It looks at 16 KB of a body and 64 KB of headers, each project has two places in it, and it has half of the processors, behind the sites. The edge waits for ten seconds, and tells visitors of that project that it is busy | `TestPlaces`, `TestFilter`; the flood in `rules-refused` |
| Somebody floods it to get past it | A project that waits gets "busy", and is not let through | `TestFilter` |
| Somebody makes it crash to get past it | A fault in the rules is caught. If it ends all the same, the next question starts it, and after some starts in a row there is an alert. Requests pass meanwhile: a site that is closed for want of a filter is worse | `TestFaults`; `rules-refused` |
| An attack comes after the first 16 KB, or in a form that the rules do not know | It gets through. The filter is a second line, not the first | – (accepted) |
| The list of attacks has what people typed, such as passwords | It has the path, and which field it was in. What was sent is not kept | `TestServer` |
| Text in the list runs in the panel, or in a terminal | It is written as text, cut short, and checked again by the agent | `TestLists`, `TestRead`; `SiteFilter.test.tsx` |
| An exception opens more than it should | It is for one rule at one path of one site, and in the audit log | `TestAttacks` |

### The page cache

The edge can keep a site's pages and give them to the next visitors ([ADR-0032](../adr/0032-fast-sites.md)). What it gives to everybody must be for everybody.

| Threat | Mitigation | Test |
|---|---|---|
| Somebody's own page is kept, and shown to others | The request that fills the cache is the edge's own. It has no cookie, no password and no address of a visitor's, so the site cannot answer it with anybody's page. Besides, an answer is not kept if it sets a cookie, is called private, varies by anything else, or has a nonce | `TestWhatTheSiteIsTold`, `TestWhatIsKept` |
| Whoever is signed in gets the page that is for everybody, or the other way round | A request with any cookie but those of a short list, or with any header that browsers do not send with every page, goes to the site as it is | `TestWhoIsAsked`; `page-cache.sh` |
| **Cache poisoning**: a forged header, host, port, method or body makes the site write something into a page, which is then kept for all | None of it is in the edge's own request. A host in other letters or with a port, a body with `GET`, and an override of the method pass the cache by. Tracking parameters are taken out of the address before the site sees it | `TestWhatTheSiteIsTold`, `TestWhoIsAsked`; `page-cache.sh` with forged headers |
| **Cache deception**: a victim follows a link such as `/account/x.css`, and their page is kept as a file | The address decides nothing. The victim's request has their cookie, so it passes the cache by, and what the edge asks for itself has nobody's data | `TestWhoIsAsked` |
| A site that shows more to the server itself, such as a debugging page | The edge's own request does not come from the server's address, but from `192.0.2.1`, which nobody has | `TestPageCache`; `page-cache.sh` |
| A link that works once, such as for a new password, is used up by the cache | The first request for an address is the visitor's own. The edge asks only for addresses whose first answer could be kept, which such answers cannot | `TestNotKept` |
| Another project empties a site's cache again and again, to have it do all the work | The word is taken over loopback only. The kernel says whose program is at the other end, and it must be the site's own project | `TestPageCache`; `page-cache.sh` with the second project |
| One project fills the memory, or asks for ever new addresses | All pages together have a twentieth of the server's memory, and one project a quarter of that. What is remembered of addresses without a page is bounded. At most 64 of the edge's own requests are on their way, and 8 to one project | `TestRoom`, `TestManyAddresses` |
| Old pages hide that a site fails | Innkeeper's own check comes over loopback and passes the cache by. Old pages say `stale`, and end after an hour | `TestSiteThatFails`; `page-cache.sh` |
| What was taken down is still shown | WordPress empties the cache when something is taken away, and so do restores. What was emptied is not kept as an old page either. Otherwise a page lasts as long as its owner chose, at most an hour | `TestEmpty`, `TestPageCacheHook` |
| The agent, as root, is led elsewhere when it puts the plugin into a site | It opens each folder without following links, makes a new file and renames it into place | `TestPageCachePlugin` |

What the cache changes for a site: one that turns visitors away by their address, as some security plugins do, does not see those who get a kept page. Guard's bans hold, as they are in the firewall.

## Known gaps (accepted for now)

- **The list of harmless cookies is ours.** If a site reads one of them on the server, such as that of a consent tool, visitors get the page for people without it. The guide says when to leave the cache off.
- **A browser that was let in stays in for 30 days**, or until the site is opened to everyone and closed again. The key is the site's, not a person's: someone who may no longer manage the project keeps their way in to a closed site until then.

- **No sites yet.** The agent does not send the table until the next pull requests of P1 slice 1. It sends the edge's settings: the ACME email from setup.
- **No WAF, rate limits or PROXY protocol yet** (ADR-0006, points 2 and 3). They come later in P1 and in P5.
- **No certificates ahead of time yet**: the paced job of ADR-0006 comes with the agent's part.
- **The control API has no authentication of its own**: the socket's permissions are its only protection. Root can always use it.
