# Rules for a site, and the filter for attacks

The server can do some things for a site before the site sees a request: lead old addresses to new ones, ask for a password, keep some people out, set headers, and refuse what looks like an attack. It does so for static sites, PHP sites and apps alike. The design is in [ADR-0040](../adr/0040-rules-for-sites-and-a-filter-for-attacks.md).

Each part has a page of its own: open the site from the project's **Sites** section, and choose it under **How it is set up**. It needs the right to manage the project. A change holds within seconds, for all names of the site, and is in the audit log.

## Where paths lead

**Add a path** leads one elsewhere, such as `/old-page` to `/new-page` or to `https://example.org/page`.

- **With `/*` at the end** it is for all below it as well: `/shop/*` to `https://shop.example.com/*` leads each page to its like. Without the second `*`, all of them lead to one page.
- **For good** tells search engines to take the new address. **For now** leaves the old one the right one.
- What came after a `?` goes along.

**Paste a list** takes many at once, one on each line: `/old /new`. Lines such as `Redirect 301 /old /new` from an `.htaccess` file work as well. A site can have 200.

To lead a whole domain elsewhere, add it to the site it leads to, and have it redirect there.

## Who may come in

Each rule is for the whole site (`/`) or for a path and all below it.

| | |
|---|---|
| **Whoever has a password** | Browsers ask for a name and a password. The site's program does not run for anybody else, so its holes are out of reach, too |
| **Only these addresses** | Such as an office's: `203.0.113.7`, or a network such as `203.0.113.0/24` |
| **All but these addresses** | It keeps out who comes from them, and nobody who changes their address |
| **Everybody** | For a path below one that is closed, such as `/api/hook`, which another service calls. It lifts the first two, not the third |

- Of two rules with a password, the one for the longer path counts. Rules for addresses all count.
- After ten wrong passwords in five minutes, an address has to wait.
- Passwords are kept as hashes, so nobody can read them again. The site does not see them either.
- If a service such as Cloudflare stands before your server, everybody comes from its addresses.

**A WordPress that only you write in** is safer with a password before `/wp-login.php`, or with `/wp-admin` for your address alone. Then leave `/wp-admin/admin-ajax.php` to **Everybody**, as many plugins call it for visitors.

## The filter for attacks

Many sites that are broken into fall to a hole in a plugin that was closed long ago. The filter knows what such attacks look like, by the rules of the [OWASP Core Rule Set](https://coreruleset.org). It is off until you turn it on.

1. Choose **Only tell**. The site gets every request, and the list below has those that look like an attack.
2. Look at the list after some days. If there is something in it that you or your visitors did, choose **This was no attack** beside it. From then on, this rule does not hold at this path.
3. Choose **Refuse**. Now the site does not see what looks like an attack.

**If somebody cannot do something in your site then**, look at the list first. The site itself never heard of it.

The list has the last seven days: when, from where, which path, and what it looked like. It does not have what was sent.

Good to know:

- **It does not make updates needless.** It knows the usual attacks. Of the samples that its makers test it with, it refuses two of three: the rest could not be told from what people do.
- **In a WordPress it knows what editors do**, and lets them.
- **It costs some of the processor**: about a thousandth of a second for a page, and a tenth for a long form. That is the project's. Pages from the [page cache](page-cache.md) are not looked at, nor are files of a static site.
- **It looks at the first 16 KB of what somebody sends**, and not into uploaded files.
- A project's requests wait for each other: two are looked at at once. Whoever floods one site slows down no other.

### For whoever looks after the server

`ik-filter` looks at the requests, beside the edge, as a user of its own without the network. systemd starts it with the first request (`innkeeper-filter.socket`), and it uses at most half of the processors and 256 MB. If it does not run, the sites go on without it, and after five minutes you get an [alert](monitoring.md). `journalctl -u innkeeper-filter` says why.

New versions of its rules come with Innkeeper's.

## Headers

They tell browsers how to treat the site. What you set here comes in place of what the site says itself, and a header with an empty value is taken out of the answers.

**Make browsers more careful** sets four that suit most sites. Browsers then use HTTPS for the site for a year, guess no types of files, show it in no other site's frame, and tell others little about where a visitor came from. Leave out `Strict-Transport-Security` if you mean to leave HTTPS, and `X-Frame-Options` if others show your site in theirs.

## Pages for errors

An HTML file of the site for each: *not found*, *not allowed*, and for an app or a static site with an app behind a path, *does not answer*. Enter its path below the site's folder, such as `/404.html`. For an app's site, make the folder `sites/NAME/public` in the project's home for it.

What the site's own program says stays as it is. WordPress has its own page for what it does not find, and so have most apps.

Without a page of yours, visitors get a short one of Innkeeper's.
