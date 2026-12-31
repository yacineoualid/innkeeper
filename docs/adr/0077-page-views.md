# 0077. Page views: how often somebody opened a page, and nothing about who

- **Status**: Accepted (2026-12-31). The owner has seen the screens and the rules, and said to build them as drawn.
- **Date**: 2026-12-31

## Context

The fourth slice of the [plan of the new interface](../ui-plan.md) draws the customer's first pages. They say how often somebody opened a page of a site: today beside its picture, and over two weeks, three months or a year on its own page.

Innkeeper counts [requests](0029-monitoring-firewall-and-guard.md). Every picture and script is one, and most of a small site's requests are from robots. The number says how busy a server is. It says nothing to whoever has a shop.

Statistics about visitors usually need a script in each page, an identifier for each visitor and, in the EU, the visitor's consent. Whoever wants that installs an app such as Umami from the [catalogue](0027-app-catalogue-and-wordpress.md). For everybody else, one number is enough, if it is honest.

## Decision

1. **The edge counts**, as it does with requests: in its memory, by host, a number and nothing else. No page's address, no visitor's, no browser's name and no cookie is written anywhere. So there is nothing to ask a visitor for, and nothing for the customer to put into a page.
2. **A page view is a page that somebody opened, and got.** The same person counts each time.
   - The request is a `GET`, and the browser says that it is for a *document*. A frame, a script that fetches a part of a page, and every picture say something else. Old browsers do not say it, and none does over plain HTTP. There, it is a page if the browser asks for `text/html`.
   - The answer is a page of HTML with status 200, or *304*: the browser's own copy of it still holds.
3. **Not counted** are robots that say so, what is not found, refused, led elsewhere or fails, WordPress behind its sign-in (`/wp-admin/` and `wp-login.php`), a site that is closed to visitors, and Innkeeper's own look at whether it works.
4. **A robot says so in its name**, the user agent. All browsers begin with `Mozilla/`, and most robots that do so as well give a word such as *bot* or the address of a page about them. Those that pretend to be a browser are counted. Nothing but watching visitors would find them.
5. **A page that the browser fetches ahead counts.** Since version 6.8, WordPress has Chrome fetch a page as soon as somebody presses the link to it, and when it opens, no other request comes. This was measured with Chromium: the first request says `Sec-Fetch-Dest: document` and `Sec-Purpose: prefetch`, and there is no second one. Without it, most page views of WordPress sites in Chrome would be missing. A site that has pages fetched ahead at the slightest touch has a few too many.
6. **They are kept by the day for two years**, so that a year can be compared with the one before, and by the hour for 90 days, as all other numbers of a site are. The drawing said two weeks for the hours. They are in the same rows as the rest, and to delete them earlier would save nothing.
7. **A day is one of the host's time zone.** The hours are the same everywhere, and *in 24 hours* is what the first page says, so that no morning looks like a fall.
8. **What is compared is over.** *212 more than before* leaves out today, on both sides. It is said only if page views were counted all that time.
9. **Whoever may see a site sees them**, and [programs](0057-for-other-programs.md) do, too: `/sites/{site_id}/page-views`.

## Consequences

- The numbers are lower than those of the requests by far, and other than those of a tool with a script in the page. Whoever blocks such scripts is counted here, and a page that an app changes by itself, without a request for a page, is not.
- They begin with the update to the version that has this. Nothing can be counted for the time before.
- A minute that a server sends twice counts once: what is new in the table of the minutes is what is added to the day, in one statement.
- With 1,000 sites that somebody visits each day, two years are 730,000 rows of about 60 bytes.

## Alternatives considered

- **Visitors instead of page views.** One has to know somebody again for that: with a cookie, or with a number made from their address and browser that changes each day. The second is what tools without cookies do. It still is about a person for as long as it lasts, and mobile networks put many people behind one address.
- **From the web server's log.** It is there for each site already, with addresses. It lacks all that the [page cache](0032-fast-sites.md) answers, which are the pages that are asked for most.
- **A script in each page.** It sees more, such as how long somebody stays. It changes the customer's pages, and many people block it.
- **Without the pages that are fetched ahead**, as tools with a script do: theirs runs when the page is shown. The edge does not hear of that.
