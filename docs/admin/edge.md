# The edge

The edge, `innkeeper-edge`, receives every web request for the sites on a server. It ends TLS, gets the certificates, and passes each request to the site's backend. Its design is in [ADR-0006](../adr/0006-edge.md).

On a single server, the installer sets it up on the main server, listening on ports **80** and **443**. Nothing else may use those ports there.

## What it does today

The edge is the first part of milestone P1. It runs and answers, but it has no sites yet: they arrive with the next pull requests.

- It serves only the hosts in its **routing table**. Another host gets no certificate, so its HTTPS connection fails; a request whose host is not a site gets **421 Misdirected Request**.
- It gets a **certificate** for a host the first time someone asks for it, and only for hosts in the table. Certificates come from Let's Encrypt.
- Plain HTTP on port 80 is redirected to HTTPS, apart from the CA's challenges.
- The agent will give it its routing table, through a local socket. The table is saved to disk, so the sites keep working when the edge restarts.

## Settings

`/etc/innkeeper/edge.env` holds the edge's settings:

| Setting | Meaning |
|---|---|
| `INNKEEPER_EDGE_ACME_EMAIL` | The contact email for the certificate authority. **Without it the edge gets no certificates**, as an account without an email can break when two certificates are asked for at once. Setup will fill it in from the *Contact email for certificates* answer once sites arrive. |
| `INNKEEPER_EDGE_ACME_DIRECTORY` | The certificate authority. Let's Encrypt by default. To try things out, use its staging service: `https://acme-staging-v02.api.letsencrypt.org/directory`. |

After a change, restart it:

```bash
sudo systemctl restart innkeeper-edge
```

## Files

| Path | What |
|---|---|
| `/var/lib/innkeeper/edge/routes.json` | The routing table, as the edge last received it |
| `/var/lib/innkeeper/edge/caddy/` | Certificates and the ACME account |
| `/run/innkeeper-edge/control.sock` | The control socket, for the agent; only root can use it |

The edge runs as the `innkeeper-edge` system user. Its only privilege is to bind ports below 1024; systemd's sandbox keeps it away from the rest of the system.

## Look at it

```bash
systemctl status innkeeper-edge
```

```bash
journalctl -u innkeeper-edge
```

The number of sites in its table and its certificate counters:

```bash
sudo curl --unix-socket /run/innkeeper-edge/control.sock http://edge/status
```

Its threats are in the [edge threat note](../security/threat-note-edge.md).
