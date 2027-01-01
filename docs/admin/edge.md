# The edge

The edge, `innkeeper-edge`, receives every web request for the sites on a server. It ends TLS, gets the certificates, and passes each request to the site's backend. Its design is in [ADR-0006](../adr/0006-edge.md).

On a single server, the installer sets it up on the main server, listening on ports **80** and **443**. Nothing else may use those ports there.

## What it does today

It serves static sites ([ADR-0020](../adr/0020-sites-and-the-edge-routing-table.md)), passes PHP sites to Apache ([ADR-0021](../adr/0021-php-sites.md)), and passes App sites, and sites' path routes, to their project's web apps ([ADR-0025](../adr/0025-process-apps-workers-and-cron-jobs.md); see [Apps, workers and scheduled jobs](processes.md#serving-a-web-app)) or container apps ([ADR-0026](../adr/0026-compose-apps.md); see [Container apps](container-apps.md#domains-and-https)).

- It serves only the hosts in its **routing table**. Another host gets no certificate, so its HTTPS connection fails; a request whose host is not a site gets **421 Misdirected Request**.
- It gets a **certificate** for a host the first time someone asks for it, and only for hosts in the table. Certificates come from Let's Encrypt.
- Plain HTTP on port 80 is redirected to HTTPS, apart from the CA's challenges.
- The agent gives it its settings and its routing table through a local socket: each site's domains and its preview address go to its document root, `~/sites/<site>/public`, and each `www.` alias redirects to its primary domain. Both are saved to disk, so the sites keep working when the edge restarts.
- A static site's files are opened beneath its document root without following any link out of it (ADR-0017). A directory serves its `index.html`, nothing is listed, and names that start with a dot (`.env`, `.git`) are not served, nor is PHP source (`.php`, `.phtml`, `.phar` and the like). FIFOs and device files are refused.
- The edge reads homes read-only, as a member of the `innkeeper-web` group: homes are `0710` and sites' directories `0710`/`2750` with that group, so it can reach the sites and nothing else.
- A host's **path routes** send path prefixes, such as `/api`, to a web app; the longest prefix that matches a whole part of the path wins, after `..` and doubled slashes are resolved, and the path reaches the app as it is. Other paths get the host's own route.
- For a web app or a container app, the edge connects to its port on `127.0.0.1` and **checks who accepted the connection**: the kernel's socket diagnostics tell which user owns the far end, and unless it is the project's, the edge answers **502** and sends nothing. So a program of another project that took an app's port while the app was down gets no visitor. As the check runs on the open connection, no other program can come between the check and its use. Connections are reused for the same project only.
- **WebSockets** pass through to web apps.
- It **compresses text** for every site: pages, style sheets, scripts, JSON, SVG and the like, from 1 KiB on, with Zstandard or gzip as the browser asks. There is nothing to set. What an app has compressed itself passes as it is, and so do images, films, web fonts and streams of events.

  You may see one plain answer where you expected a compressed one: whoever has a cookie of the site gets those when *another* site makes their browser ask. Otherwise the length of an answer could tell that other site what is in it.

## Keeping pages for the next visitors

The edge can keep a site's pages and give them to the next visitors, without the site's work. This makes a busy site much faster. See [the page cache](page-cache.md).

It also follows the [rules of a site](site-rules.md), and has its requests looked at for attacks.

## Closing a site to visitors

A site can be closed to visitors ([ADR-0027](../adr/0027-app-catalogue-and-wordpress.md), decision 4). A new app of the [catalogue](app-catalogue.md) is from the start; any other site with **Close it to visitors for a while**, on [its page](first-pages.md#a-sites-page), for instance while you work on it.

- **Visitors** get a short page, *This site is being set up*, with status **503**, on every path. Search engines come back later and keep what they had.
- **Open in this browser** opens the site in a new tab and lets that browser in, on that domain, for 30 days. It works for the site's domains and its preview address, each on its own. It needs the right to manage the project, and is in the audit log.
- **Open to everyone** ends it. Close the site again, and it has a new key: browsers that were let in before are visitors again.
- **What calls the site from elsewhere is a visitor too**: webhooks, payment services, monitoring, and apps that use its API. Open the site before you count on them.
- Certificates are still issued and renewed.

The panel gives the new tab a key after the address's `#`, which browsers do not send. A page of the edge's own, at `/.innkeeper/open`, takes it and sets a cookie. The edge removes that cookie from each request, so the app never sees it. The address `/.innkeeper/open` is the edge's on every site.

## The panel

The edge of the main server also serves the panel, at [its own address](installation.md#the-panels-address). That address is in the edge's settings below and not in the routing table, so the panel can be reached even if the database or the agent has a problem.

The control plane listens for it on a Unix socket, `/run/innkeeper-core/edge.sock`, which only the edge and root can use. There the edge says which address a visitor has. So Guard, the limits on sign-ins and the audit log know who it was. While the control plane restarts, requests wait up to 10 seconds. After that, a page says that Innkeeper does not answer, and tries again.

## Settings

**The contact email for certificates** comes from setup, and is optional. Let's Encrypt [no longer writes](https://letsencrypt.org/2025/06/26/expiration-notification-service-has-ended) about certificates that expire: Innkeeper [does that](monitoring.md#alerts).

The control plane gives it to the edge of every server with the edge role, through the server's agent, as soon as the answer is saved and whenever the agent reconnects. The edge saves it and reloads in place: open connections and certificates are kept, and requests in progress get 10 seconds to finish.

`/etc/innkeeper/edge.env` holds the settings that do not come from setup:

| Setting | Meaning |
|---|---|
| `INNKEEPER_EDGE_PANEL` | The panel's host name, on the main server. The installer sets it, with `INNKEEPER_PUBLIC_URL` in `core.env`. |
| `INNKEEPER_EDGE_ACME_DIRECTORY` | The certificate authority. Let's Encrypt by default. To try things out, use its staging service: `https://acme-staging-v02.api.letsencrypt.org/directory`. |
| `INNKEEPER_EDGE_ACME_EMAIL` | A contact email for an edge that runs without Innkeeper's agent. The one from setup replaces it. |
| `INNKEEPER_EDGE_ACME_ROOT` | A PEM file of the CA that signs the certificate authority's own HTTPS certificate, for a test CA such as Pebble. Not needed for Let's Encrypt. |

After a change to this file, restart the edge:

```bash
sudo systemctl restart innkeeper-edge
```

## Files

| Path | What |
|---|---|
| `/var/lib/innkeeper/edge/routes.json` | The routing table, as the edge last received it. For a closed site it has the SHA-256 of the key, not the key |
| `/var/lib/innkeeper/edge/settings.json` | The settings from the control plane, as the edge last received them |
| `/var/lib/innkeeper/edge/caddy/` | Certificates and the ACME account |
| `/run/innkeeper-edge/control.sock` | The control socket, for the agent; only root can use it |

The edge runs as the `innkeeper-edge` system user. Its only privilege is to bind ports below 1024; systemd's sandbox keeps it away from the rest of the system.

## Look at it

In the console, the page of a server with the edge role says at **What it does → Websites** for how many addresses it answers, whether it gets certificates, and what is wrong if something is. **Certificates…** has them with the day until which they are good, the soonest first. One that runs out within 14 days is marked. A new certificate shows within seconds; the rest is refreshed every 10 minutes, and whenever the edge's settings change.

On the server:

```bash
systemctl status innkeeper-edge
```

```bash
journalctl -u innkeeper-edge
```

The number of sites in its table, whether it gets certificates, and its certificate counters:

```bash
sudo curl --unix-socket /run/innkeeper-edge/control.sock http://edge/status
```

The settings it uses:

```bash
sudo curl --unix-socket /run/innkeeper-edge/control.sock http://edge/settings
```

Its threats are in the [edge threat note](../security/threat-note-edge.md), those of web apps in the [processes threat note](../security/threat-note-processes.md), and those of container apps in the [containers threat note](../security/threat-note-containers.md).
