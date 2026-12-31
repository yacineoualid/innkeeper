# The page cache

A page of WordPress or another app is made anew for each visitor, though it is the same for nearly all of them. With the page cache, the server keeps such a page for a while and gives it to the next visitors at once. The design is in [ADR-0032](../adr/0032-fast-sites.md).

In our measurement, the home page of a small WordPress came 57 times a second without it, and some 50,000 times with it.

## Turn it on

It is off until you turn it on for a site: with the switch **Fast pages** on [the site's page](first-pages.md#a-sites-page), which keeps each page for ten minutes. **How it works**, beside it, has other times. It needs the right to manage the project, and is in the audit log.

- **A minute** suits most sites.
- **10 seconds** suits one whose pages change all the time, such as a news ticker. It still takes nearly all of the load off when many come at once.
- **10 minutes or an hour** suits one that hardly changes.

It is there for PHP sites, and for sites of web apps and container apps, with their path routes. A static site has none, as the server gives its files from its own hand anyway.

## What visitors get

- **Most get the kept page.** They can see a change to the site as late as the time that you chose, and no later.
- **Whoever is signed in, has something in a basket or has left a comment** gets their pages from the site itself, always. The server knows them by their cookies. Only cookies of well-known statistics, advertising and consent tools do not count, as those are read in the browser only.
- **If the site fails, visitors get the last page that worked**, for up to an hour. You get the [alert](monitoring.md#alerts) all the same, as Innkeeper's own check goes to the site itself. A site can forbid this for a page with `Cache-Control: must-revalidate`.

## When it is emptied

- **When something changes in WordPress**: a post, page, menu, category, theme, plugin or setting that visitors see. A comment that appears empties its page and the home page only, and so does a product whose stock or price changed. For this, Innkeeper puts a small plugin into the site while the cache is on. WordPress lists it under **Plugins → Must-Use** as *Innkeeper page cache*. It goes when you turn the cache off.
- By **Empty the cache**, next to the time.
- When Innkeeper changed something: an update of WordPress or its undo, a restore, a build, a start or restart of an app, or a change to the site.

A file that you change over SFTP or in the file browser shows once the page's time is over, or when you empty the cache. So does a change that a program writes into WordPress's database past WordPress. Your own code in WordPress can empty the cache with `do_action('innkeeper_empty_page_cache')`.

**Other programs** of the project can empty it too, on the server: a PHP site, a web app, a scheduled job, or you over SSH. No password is needed, as the edge asks the kernel whose program it is.

```bash
curl -X POST --resolve example.com:443:127.0.0.1 https://example.com/.innkeeper/cache
```

This empties the whole site. To empty some pages only, send their paths, one per line: with `--data-binary $'/news/\n/'`, all pages under `/news/` and the home page go. Programs in containers cannot do this yet.

## What is kept, and what is not

An answer is kept if the site says nothing against it:

| The site's answer | |
|---|---|
| A page, a style sheet, a script, an SVG drawing or a feed, with status 200 | Kept |
| It sets a cookie | Not kept |
| `Cache-Control` has `private`, `no-store` or `no-cache` | Not kept |
| `Cache-Control: max-age` or `s-maxage`, or `Expires` | Kept no longer than that |
| Data such as JSON, or plain text | Kept only if the site gives a time |
| `Vary` with anything but `Accept-Encoding` and `Cookie` | Not kept |
| A `Content-Security-Policy` with a nonce | Not kept |
| Images, films, downloads, and anything over 2 MiB | Not kept |

Phones have pages of their own, as some sites look different there.

**Leave it off** for a site that answers by the visitor's language, country or browser and does not say so with `Vary`. Everybody would get the same.

A plugin that turns visitors away by their address, as some security plugins do, does not see those who get a kept page. [Guard's](guard.md) bans hold all the same.

## See what it does

Each answer of a site with the cache on says where it came from:

```bash
curl -sI https://example.com/ | grep -i innkeeper-cache
```

| `Innkeeper-Cache` | |
|---|---|
| `hit` | From the cache. `Age` says for how many seconds it has been there |
| `miss` | From the site just now, and the next visitors get it from the cache |
| `pass` | From the site, for this visitor only |
| `stale` | The last page that worked, as the site fails |

The first answer for an address is always the site's own. The page is kept from the second one on, if somebody asks within ten minutes.

In the site's own log, the cache's requests come from the address `192.0.2.1`. Visitors who got a kept page are not in it.

How large the share of kept answers is, the site's page shows behind **All requests, and how fast they were answered**.

**WordPress on another path**: the plugin comes to a WordPress in the site's own folder, with its `wp-content` beside it. If yours has its folders elsewhere, as with Bedrock, the pages go when their time is over, or by the command above.

**Plugins that keep pages themselves**, such as WP Super Cache, go on working. They are not needed with this cache, and two caches make it harder to see why a page is old.

## Memory

The pages are in the edge's memory, compressed. Together they take at most a twentieth of the server's memory, at least 32 MiB and at most 512 MiB. One project can fill a quarter of that. When it is full, the pages that nobody asked for the longest go. After a restart of the edge, it starts empty.
