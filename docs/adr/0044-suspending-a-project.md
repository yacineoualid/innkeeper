# 0044. Suspending a project

- **Status**: Proposed (accepted with its merge). The owner had agreed beforehand to the recommendations for what is left of P2
- **Date**: 2026-12-26

## Context

At the end of P2 its [plan](../p2-plan.md), the [feature matrix](../03-feature-parity-matrix.md) and the code were compared. The matrix has WHM's *Account Functions* in P2. One of them had no design and no slice, and nobody noticed: **nobody can suspend a project.**

Whoever has customers needs that:

- A site was broken into, and gives its visitors harmful files or attacks others. Its owner cannot be reached until Monday.
- Somebody writes to the host that a site breaks the law, and the host has to act within hours.
- A customer has not paid for months.

Today the host can stop a project's mail ([ADR-0038](0038-spam-and-trust.md)), and close each site by hand, which its owner can open again. What remains is to remove the project. That is far too much: with it goes what one needs to find out what happened.

The development plan has *automatic* suspension in P3, for bills that are not paid. This is what it will build on.

There is a base. A project whose data is still to come back from a backup is **held** ([ADR-0028](0028-backups.md), decision 11): its sites are closed, nothing of it runs, and nobody signs in as it.

## Decision

1. **Staff suspend a project, and let it go on.** Owners and system administrators do, in the console's list and on the project's page, and give a reason. The project's people read the reason. Everything stays as it is, and is there again when the project goes on.

2. **What stops, at once:**
   - its sites: visitors get a page that says the site is not available, with the status 503, so that search engines keep what they know of it. The page does not say why. That is between the host and the customer;
   - its programs: PHP, web apps, workers, jobs, container apps and builds. What still runs is ended, sessions over SSH and terminals included;
   - signing in: over SSH and SFTP, and to its mailboxes by mail programs and in webmail. So nothing goes out in its name.

3. **What goes on:**
   - **Mail still comes in**, and what leads elsewhere is passed on. Mail that is refused is lost, and that would hurt people who have nothing to do with it.
   - **Its DNS**, without which there is no mail, and its certificates. So all is there at once when the project goes on.
   - **Its place in the plan** stays taken.

4. **Its people see it, and change nothing.** They see the project with the reason, its settings and its backups. Whatever changes something is refused, and so are files, terminals, database tools and downloads. This is decided where it is decided whose project it is ([ADR-0034](0034-customers.md)): in a suspended project, customers and guests have only the permissions to see. So no method can be forgotten.

5. **Staff can do all that they can otherwise.** They look into files and databases, open a terminal, and put things back from a backup. That is how a project that was broken into is repaired: suspend it, put back the files of last week, update the plugin, and let it go on. What would run something of the project, such as a job or an update of WordPress, says that the project is suspended.

6. **Nightly backups rest.** What was harmful would otherwise push out the good ones: after a month, all backups would be of the state in which it was suspended. Those that are there stay. Staff can make one by hand, and a project that is removed gets its last one, as others do. Mail that comes in meanwhile is in none, until the project goes on.

7. **Its owners get an email**, when it is suspended and when it goes on, whatever emails they chose to get. The host can leave that out, as when somebody else asked them to stay silent.

8. **No alerts** about its sites. They are down because somebody wants that.

9. **Several at once.** The console's list of projects can be searched, shows only those that are suspended, at their limits or not in order, and does a thing to all that are chosen: suspend them, let them go on, or give them a plan. This is what WHM's *Multi Account Functions* are used for.

10. **All of it is in the audit log**, with the reason.

### How

- `hosting_accounts` has when, by whom and why. The contract has `SuspendAccount` and `ResumeAccount`, with the permission `projects.manage`, which only staff have.
- `AccountSpec` says `suspended`, beside `held`. The agent treats both alike where it is about running and signing in. A suspended project may be looked into, and what is put back goes into a project that is not running.
- When an account becomes suspended, the agent has everything of it reconciled, and then stops its systemd slice, in which all of its processes live.
- The edge learns of a site that it is suspended, to show the other page. Its lock is closed as well, so that an edge that does not know the word yet keeps it closed.
- A mailbox of a suspended project has no password that fits, and its open sessions are ended.

## Questions for the owner (recommendations taken as agreed beforehand)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **What of mail that comes in?** | (a) It is taken and kept. (b) It is refused. | **(a)**. Who writes to a suspended shop has done nothing wrong, and the shop needs those messages when it goes on. |
| Q2 | **What do its people see?** | (a) All, with the reason, and change nothing. (b) Only that it is suspended. | **(a)**. They have to understand what they should do about it. |
| Q3 | **Can they still take their data with them?** | (a) They ask the host. (b) Files and databases stay open for downloads. | **(a)**. If it was suspended for what is in the files, the host has to look first. Staff can download a backup and hand it over. |
| Q4 | **May a customer still make new projects?** | (a) Yes, in the places that they have. (b) No. | **(a)**. A site that was broken into says nothing about the next one. A host who wants to stop a customer takes away the places. |

## Not here

- **Suspending by itself**, for bills (P3) or traffic. A shop that goes dark on its best day is nobody's wish ([ADR-0035](0035-plans-and-a-fair-share.md), Q3).
- **A page of the host's own** for suspended sites: with resellers' own names and colours (P4).

## Consequences

- A host can act within a minute without destroying anything.
- One more state that everything has to heed. It uses the paths of a held project, which the checks go through already.
- Whoever takes over an account on the staff can stop all customers. They could remove all projects before, too. Both ask for a passkey again, and are in the audit log.

## Pull requests

1. This design, and the matrix and the plan as they are.
2. The server: contract, database, who may do what, the agent and the edge.
3. The console and the panel, the guide, the threat note, and the checks.
