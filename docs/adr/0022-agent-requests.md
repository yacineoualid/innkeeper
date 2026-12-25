# 0022. Agent requests: the control plane asks, the agent answers

- **Status**: Accepted (2026-12-24)
- **Date**: 2026-12-19

## Context

The agent's stream (ADR-0012) carries the desired state to each server and status reports back (ADR-0013). That suits what a server must *be*: the control plane stores it, and the agent applies it whenever it can. Some features need something else: to **ask** a server and wait for its answer.

- **A site's latest log lines**, in the panel. ADR-0021 (decision 5) plans them; slice 3 ships the logs without the panel's view, for want of this channel.
- **The file manager and the web terminal** (slice 5).
- Later: listing an account's databases and their sizes, browsing a backup before a restore, and checks such as "does this host answer from the server?".

What exists:

- **The agent dials out** (ADR-0004): servers need no inbound port, and the control plane cannot open a connection to an agent.
- **One mutual-TLS stream per server** (ADR-0012), a bidirectional Connect stream over HTTP/2. ADR-0012 foresaw "commands" joining it.
- **A registry of connected servers** in the control plane (`internal/nodes`): for each server, its stream, a way to wake it and a way to close it.

## Decision

1. **Requests ride the existing stream.**
   - The control plane sends an `AgentRequest` in `ConnectResponse`: a random ID, a deadline and one typed body.
   - The agent answers with an `AgentResponse` in `ConnectRequest`: the same ID, and either a typed result or an error.
   - Requests are not stored. A server that is not connected gets none: the caller hears at once that the server is offline. A stream that ends with requests pending fails them the same way.
2. **Requests are typed.** Each kind is a message of its own in `agent.proto`, checked on both sides. There is no generic "run this command" or "read this path".
   - The first kind is `ReadSiteLog`: an account, a site, which log (access or error) and how many lines. The answer holds the lines, the log's size, and whether it was cut short.
   - The agent finds the file itself, from its own layout. It refuses a site that is not in its desired state, reads only the end of the file (at most 256 KiB), and opens it without following links.
3. **Limits.**
   - A request has a deadline: 10 seconds by default, at most 60.
   - An answer holds at most 1 MiB.
   - An agent runs at most 8 requests at once, apart from its reconcile worker, so a long package install does not hold up a log read. A ninth request waits until its deadline.
   - The control plane keeps at most 32 requests pending per server, and refuses more as "busy".
4. **Errors** come back as a code and a message: `UNSUPPORTED` (an agent that does not know the kind), `NOT_FOUND`, `INVALID`, `BUSY` and `FAILED`.
   - The API maps them to Connect codes.
   - `UNSUPPORTED` reads, in the panel, as "this server's agent is too old for this; update it".
5. **Authorization stays in the control plane.**
   - The API handler checks the user's permission, and that the object (site, account) is one the user may see, before it sends anything.
   - The agent trusts the control plane, as it does for the desired state. It still checks every request against its own desired state and the limits above, so a mistake in the control plane cannot become a read of any file.
6. **Bulk and interactive work goes through tunnels** (slice 5, Q1).
   - For a terminal or a file transfer, the request asks the agent to open `AgentService.Tunnel`. This is a new bidirectional RPC that the agent dials, with the request's ID in its first message.
   - Each tunnel is its own HTTP/2 stream with its own flow control. A large download or a busy terminal then cannot hold up the heartbeats and the desired state.
   - The control plane accepts a tunnel only for a request it sent that server, and closes one that nobody claims before the deadline.
7. **The first use, in slice 3: reading a PHP site's logs in the panel.**
   - `SiteService.ReadSiteLog` takes a site, which log and a number of lines: 100 by default, at most 1,000.
   - The site's page shows the lines, with a button to fetch them again (Q3).
   - The browser test reads the PHP site's access log and finds its own request in it.

## Questions for the owner

The owner took all three recommendations on 2026-12-19.

| | Question | Recommended and decided |
|---|---|---|
| Q1 | **How terminals and file transfers travel.** (a) A tunnel per session, a stream of its own that the agent opens (decision 6). (b) Everything on the one stream, divided into numbered frames. | **(a)**. HTTP/2 gives each tunnel its own flow control, so one busy session cannot slow the heartbeats, the desired state or other sessions. One stream would need flow control of Innkeeper's own. |
| Q2 | **Who may read a site's logs, and is each read audited?** Logs hold visitors' addresses and the pages they asked for, which is personal data. (a) Anyone with `hosting.read`, with no audit event per read. (b) A new permission, `hosting.logs`, with an audit event per read. | **(a)** for now. Only staff use the console and panel in P1, and `hosting.read` already shows them the sites. A per-read audit event would mostly be noise. Customers' own logins (P2) will see only their own sites' logs. Terminal sessions and file changes (slice 5) will be audited. |
| Q3 | **A live view of the logs.** (a) In P1: lines as they are written, through a tunnel. (b) Later: P1 shows the latest lines, with a button to fetch them again. | **(b)**. It needs no tunnel and covers what people look for, such as the error a page just gave. A live view can come with tunnels in slice 5. |

## Consequences

- **The control plane's registry gains**, for each server, a queue of requests to send and a table of pending requests, each with its deadline and its waiting caller.
- **The agent gains** a small request handler, apart from its reconcile worker.
- **A new kind of request** means a new message in `agent.proto`, a check on each side, and a test. An agent that does not know it answers `UNSUPPORTED`.
- **Several control-plane processes, after 1.0:** a request must reach the process that holds the server's stream. Until then one process holds them all. Later it can be forwarded between processes (PostgreSQL's `LISTEN`/`NOTIFY`, or a call between processes), like closing a stream on removal (ADR-0012, consequences).
- **The pull request:**
  - the contract;
  - the control plane's routing of requests, with deadlines and limits;
  - the agent's handler with `ReadSiteLog`;
  - `SiteService.ReadSiteLog`;
  - the panel's view of a PHP site's logs.

  It comes with a test of the whole route over a real stream, agent tests (the tail, the limits, links), and the step in the browser test.

## Alternatives considered

- **An API on each agent that the control plane calls.** Every server would need an inbound port and a second direction of trust. ADR-0004 chose outbound connections only.
- **Desired-state objects for reads**, such as a "log snapshot" object that the agent fills in its report. These are stored, slow and applied in order, and reports are not meant for bulk or private data.
- **The agent sends logs to the control plane all the time.** That means volume and storage for data rarely looked at. A store for logs and metrics is a decision of its own (slice 10).
- **SSH from the control plane to the servers.** It would be a second way to be root on every server, with its own keys to keep safe.
- **Terminals and files on the one stream** (Q1, b). One slow reader would hold up the heartbeats and the desired state, and Innkeeper would need flow control of its own.
