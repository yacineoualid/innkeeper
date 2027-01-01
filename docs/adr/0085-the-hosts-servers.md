# 0085. The host's servers: one line each, advice that also says what is in order, settings that can be found, and six questions to begin with

- **Status**: Accepted (2027-01-01). The owner asked for all the slices that are left to be drawn and then built, without waiting for a look in between. The screens are on the canvas.
- **Date**: 2027-01-01

## Context

What a host sets up once, and looks at when something is wrong, had grown page by page. A server's page was fifteen boxes, one below the other: curves, services, disk limits, the scanner, mail, FTP, the firewall, and a button to restart between them. *Settings* began with the answers of the setup as they were given, under the names of its steps, with boxes for other things after them. Who wanted to change the relay for emails had to know that it was an answer to question five. *Advice* said only what is wrong, so an empty page could mean that all is well, or that nobody had looked.

The setup asks eight questions. Some of them, such as the roles of the first server, are ones that nobody can answer on the first day, and that have one good answer.

And a server with two hundred accounts that come from cPanel was a table with a filter of eight entries. Which of them wait for a person had to be put together from three of its columns.

## Decision

1. **Servers are a list with one line each**: what it does, how many sites it has, and how busy and how full it is. The lamp is only for one that needs somebody. *Add a server* is a window: what it is for, the command that one runs there, and a line that waits until the server calls. What it can be for is what a second server is good for today: websites with all that they need, or a second name server. Whoever wants something else chooses each job.
2. **A server's page has three parts, each with an address**: how it does, what it does, and who gets in. The curves are small, and stand together with one choice of time. What is set up once is a sentence with a button, as on the host's [other pages](0084-the-hosts-money.md).
3. **Advice says what was looked at and is in order, too** (`ListAdviceResponse.in_order`).
   - A sentence stands there only for what somebody looked at. If the DNS did not answer, or a server has not said yet whether it waits for a restart, neither side says anything.
   - It is never there beside advice about the same. A test goes through both sides.
4. **Settings are what was said once and holds until somebody changes it**, as sentences in four groups: this installation, email, backups, AI. Each form opens in a window.
   - **They have a search of their own.** It finds a setting by words that people use for it, such as *SMTP* for where emails go, and says where else something is set, such as the name on bills.
   - Staff, brands, programs, what happened, and jobs stay the tabs beside them.
5. **Each account that moves here stands in one place** (`Move.stand`): it needs somebody, it comes, it is here, it is ready, it is being switched over, or it is live.
   - The server works it out of the state of the move, the comparison and the switch. The list of old servers counts with the same rule (`OldServer.stands`), so the two cannot say different things.
   - A site that only looks *different* counts as ready: news and prices change all day. One that is *worse* here needs somebody, until they say that it is good enough.
6. **The setup asks six questions at most, one at a time**: what it is for, how many servers there will be, what it is called, where emails go, where backups go, and who sells.
   - How many servers there will be is asked only of a hosting business. For one's own sites, or those of clients, the answer would change nothing, and a server can be added whatever was said.
   - What the server does is asked only of whoever opens it: the first one does everything.
   - AI is not asked. Nobody needs it on the first day, and it has its place in the settings.
   - What can wait has *Ask me later*. At the end stands what was left, each with its button, and the three things that most people do next.
7. **Nothing that could be changed cannot be changed now, and all addresses stay.** Who may do what stays as it was.

## Consequences

- The first pull request has what the server learns. The pages come in five more: servers; advice, sign-ins, updates, jobs and the log; settings, staff, brands and programs; moves; and the setup.
- No migration. `ServerLoad.sites` says how many sites a server has.
- The guides for servers and settings are written anew where they said where something is.

## Alternatives considered

- **Advice that lists what is in order for each server and project.** A host with forty servers would read four hundred lines to learn that all is well. So it is said once, with the servers where that is so.
- **Working out in the browser where an account stands**, from what it gets anyway. The list of old servers has no accounts, only counts. And the next page that needs it would do it again, a little differently.
- **Settings in the field *Find or do* only** ([ADR-0080](0080-find-or-do.md)). It finds pages. Whoever is on the page of settings already wants to see them get fewer, not to leave.
- **A setup without any questions.** Innkeeper would have to guess whether it is for one's own sites or for customers, and who sells. It would guess wrong for half of all people, and the wrong pages would be in the menu.
