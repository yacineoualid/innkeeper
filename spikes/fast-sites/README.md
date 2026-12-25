# Spike: what makes a busy PHP site fast

Slice 13 of the [P1 plan](../../docs/p1-plan.md) was to bring NGINX as a second web server for PHP sites, as the faster one. This spike asked first how much faster. The decision is [ADR-0032](../../docs/adr/0032-fast-sites.md).

`run.sh` sets up one WordPress with one pool of PHP, as Innkeeper sets it up, and asks for its home page and its largest style sheet as browsers do: through Apache with `.htaccess`, through NGINX, and through NGINX with its page cache. It asks each straight, and through the real `innkeeper-edge` with TLS.

## Results

On 2026-12-24, in Claude's container: 4 processors that the load tool shares, Ubuntu 24.04, Apache 2.4.58, NGINX 1.24.0, PHP 8.3.6 with OPcache, WordPress 7.2 with 40 posts. 16 visitors at once for the page and 64 for files, 5 seconds each. A run before it differed by up to a seventh.

| What | A second | Median | One answer |
|---|---|---|---|
| Apache: home page | 49 | 317 ms | 16,614 bytes |
| NGINX: home page | 50 | 314 ms | 16,897 bytes |
| NGINX with its page cache: home page | 2,404 | 6.8 ms | 16,897 bytes |
| Edge, Apache: home page | 52 | 306 ms | 16,614 bytes |
| Edge, NGINX: home page | 48 | 323 ms | 16,897 bytes |
| Edge, NGINX with its page cache: home page | 2,391 | 6.5 ms | 16,897 bytes |
| Edge, Apache: style sheet | 1,216 | 47 ms | 19,533 bytes |
| Edge, NGINX: style sheet | 1,774 | 35 ms | 20,053 bytes |
| Edge alone (a static site): style sheet | 19,234 | 3.1 ms | **143,191 bytes** |
| Edge alone: the home page's bytes, compressed before | 51,449 | 1.1 ms | 16,614 bytes |

What it shows:

- **NGINX makes no page of PHP faster.** PHP takes some 75 ms of a processor for one, and the web server next to nothing.
- **A page cache makes them some 50 times faster**, and nearly 1,000 times if it keeps the page compressed. NGINX compresses it again for each visitor, which is all that its 2,400 are held up by.
- **Files: NGINX is faster by half**, for the same reason: both compress a style sheet for each visitor.
- **The edge compresses nothing.** A static site's style sheet is seven times as large as it need be. The same goes for web apps and containers that do not compress by themselves.
- **Memory** does not decide: Apache took 11 MiB and NGINX 6.

**After the edge learnt to compress** (slice 13's second pull request; 3 seconds each, the same day):

| What | A second | Median | One answer |
|---|---|---|---|
| Edge, Apache: style sheet, compressed by Apache | 1,280 | 45 ms | 19,533 bytes |
| Edge, Apache: style sheet, compressed by the edge | 4,138 | 14 ms | 21,796 bytes |
| Edge alone (a static site): style sheet | 6,234 | 10 ms | 21,821 bytes |

**With the edge's own page cache** (the third pull request; 64 visitors at once, 3 seconds each, the same day):

| What | A second | Median | One answer |
|---|---|---|---|
| Edge with its page cache, Apache: home page | 51,467 | 1.0 ms | 17,096 bytes |
| Edge with its page cache, Apache: style sheet | 48,032 | 1.1 ms | 20,522 bytes |

What WordPress says of its answers, which a cache must heed: for somebody who is signed in, and for the sign-in page and "not found", `Cache-Control: no-cache, must-revalidate, max-age=0, no-store, private`. For everybody else nothing, and no cookie.

Not measured: a shop, a large database, many sites, a real network, and AlmaLinux.
