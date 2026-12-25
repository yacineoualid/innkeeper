# 0020. Sites, their domains and the edge's routing table

- **Status**: Accepted (2026-12-24)
- **Date**: 2026-12-18

## Context

Slice 2 of the [P1 plan](../p1-plan.md) brings sites, static ones first. On a personal server a site belongs to a project, which is a hosting account (D1). Classic PHP sites follow in slice 3, apps in slice 6, so the model must take other kinds later.

What exists:

- **The edge** (ADR-0006) routes a host to a backend address and gets certificates on demand for the hosts in its routing table. Its settings already come through the desired state. Its routing table can still only be set through its control socket.
- **The desired state** (ADR-0013) carries objects to each server's agent and their state back.
- **ADR-0017** decides how web servers read account files:
  - homes `0710` and document roots `0750`, with the group `innkeeper-web`;
  - the web servers' users in that group;
  - the edge opening files with `internal/webfs`, race-free.
- **The edge's unit** runs as `innkeeper-edge` with `ProtectHome=yes`, so today it cannot read any home.
- **P1 runs on one server:** the edge and the sites are on the main server. Sites on other servers come with multi-server support (plan §4.4).

## Decision

1. **A site** belongs to one project. It has:
   - a **name**: 3 to 32 lowercase letters, digits and hyphens, unique within the project;
   - a **kind**: *static* in slice 2;
   - its **domains**: host names, one of them primary. A host name belongs to one site in the whole installation. P1 takes no wildcards.
   - a **document root**: `~/sites/<site>/public` in the project's home, fixed in P1;
   - **HTTPS only**: plain HTTP is redirected, as the edge already does for every host.

   Adding `example.com` also offers `www.example.com`, which redirects to the primary domain.
2. **Each site is an object of kind `site`** in its project's server's desired state. The object carries:
   - the account's name and UID;
   - the site's name and kind;
   - its document root;
   - its domains and their redirects.
3. **The agent's site reconciler:**
   - **creates the document root** (owner the account, group `innkeeper-web`, `0750`), with a placeholder `index.html` only if the root is empty;
   - **builds the routing table** of the server's edge from all its site objects, and replaces it through the socket when it changes. The agent owns the table: what is not in the desired state is not routed;
   - **on removal, takes the site's routes away** and leaves its files, which go with the project.
4. **The edge serves static sites itself.** A route has a backend (a reverse proxy, for later kinds), a static root, or a redirect:
   - **Static:** files are opened with `internal/webfs` beneath the account's home. The edge serves `index.html` for a directory and lists no directory. Dot-files are refused. `http.ServeContent` gives ranges, `ETag` and `Last-Modified`.
   - **Redirect:** `308` to the primary domain, keeping the path and query.
   - **The unit:** `ProtectHome=read-only` instead of `yes`, and `SupplementaryGroups=innkeeper-web`.
   - **The group:** the agent's package creates `innkeeper-web`. The account reconciler moves homes to `0710` with that group (ADR-0017, decision 1).
   - **SELinux:** the edge runs in `unconfined_service_t`, which may read `user_home_t`. The server checks confirm it.
5. **Certificates:** every domain of a site is in the table, so on-demand issuance covers it (ADR-0006). The panel shows each domain's state:
   - whether its `A` and `AAAA` records point at the server, which the control plane checks;
   - its certificate, from the edge's report.
6. **Previews:** each site gets `<site>-<project>.<preview domain>`.
   - Until the project domain is registered (D2), the preview domain is the server's public IPv4 address under sslip.io, such as `blog-alice.203-0-113-10.sslip.io`.
   - A server without a public IPv4 address in setup gets no preview.
7. **DNS records:** P1 hosts no DNS, so the panel shows the records to add at the DNS provider: `A` and `AAAA` with the server's public addresses from setup, for each domain.

## Questions for the owner

The owner took all three recommendations on 2026-12-18.

| | Question | Recommended and decided |
|---|---|---|
| Q1 | Where a site's files live. | `~/sites/<site>/public`, so a project holds several sites. `cpmove` imports map `public_html` to a site. The cPanel habit, `~/public_html`, fits one site per account only. |
| Q2 | Previews before the project domain. | sslip.io names, as D2 planned, so slice 2 does not wait for the domain. |
| Q3 | `www.` | Offered with each new domain, redirecting to the primary domain. The other way round (apex to `www`) is a choice per site later. |

## Consequences

- The edge reads account files. Its threat note gains the rows for that; `webfs` and the `mknod` filter are what keep it safe (ADR-0017).
- The agent, not the control plane, assembles the routing table. A server serves exactly what its desired state says, also while the control plane is unreachable.
- A site's state is per site and per domain: placed, document root ready, routed, DNS pointing, certificate issued.
- Slice 2's pull requests:
  1. the contract, the store, the control plane's API and placement, and the panel's site list and form with the DNS records to add;
  2. the site reconciler, the edge's static and redirect routes, the permissions and the unit change;
  3. the domains' DNS checks, their certificate state in the panel, and previews;
  4. the server checks: a static site made in the browser test and fetched through the edge with Pebble, plus the static-file spike's link attack against the edge.

## Alternatives considered

- **Route objects per domain, assembled by the control plane:** the agent knows the document roots and applies them, so the state belongs with the site.
- **The whole table as one object:** large objects, and no state per site.
- **Apache or NGINX for static sites:** one more service per site. The edge already ends TLS, and the spike found `webfs` race-free.
- **A static file server per account** (plan §7.3's fallback): not needed after the spike.
