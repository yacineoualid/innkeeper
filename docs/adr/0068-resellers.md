# 0068. Resellers

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P4 on 2026-12-28
- **Date**: 2026-12-29

## Context

The tenth slice of the [P4 plan](../p4-plan.md#10-resellers-l). Many who have servers with cPanel do not only have customers, but customers who have customers: agencies, web designers, small hosts without a server. They cannot move here as long as there is no place for these.

WHM gives a customer [rights to its own interface](https://docs.cpanel.net/whm/resellers/edit-reseller-nameservers-and-privileges/), from a list of about seventy, up to all of root's. It can limit how many accounts they make, how many of each package, and how much disk space and traffic these have. A host can [suspend or terminate](https://docs.cpanel.net/whm/resellers/view-reseller-usage-and-manage-account-status/) all accounts of a reseller at once, and [give many accounts to one](https://docs.cpanel.net/whm/resellers/change-ownership-of-multiple-accounts/).

### What is there

- **A project belongs to a customer**, and one check in one place knows whose everything is that a call names ([ADR-0034](0034-customers.md)). There are two kinds of people: the staff, who may touch everything, and customers, who may touch what is theirs.
- **Plans** say what a project may have, **places** how many projects of a plan a customer may make for themselves ([ADR-0035](0035-plans-and-a-fair-share.md)).
- **Brands** give customers a name, an address and accounts apart from the others ([ADR-0067](0067-several-names.md)).
- **The staff's pages** for customers, projects, plans and tickets. What they show depends on what somebody may do.

### What a count showed

Our contract has 660 methods. 269 of them need one of the rights that somebody has to have who looks after customers, their projects, people, plans, tickets and a brand:

| | |
|---|---|
| Methods that say in the contract whose project or customer they are about | 193 |
| Methods about something that the caller has open | 7 |
| Methods that name nobody's thing, as only the staff could call them until now: lists, new customers, plans, tickets, brands | 69 |

So the check that keeps customers apart can keep resellers apart, too. Those 69 have to say more, or stay with the staff.

## Decision

### What a reseller is

1. **A reseller is a customer who has customers.** They stay a customer of the host, with projects, bills and tickets of their own. Besides, they look after others. The host's staff make a customer a reseller, or somebody buys it (decision 16).
2. **One level.** A reseller's customer cannot be a reseller (Q1).
3. **Their people work with the roles that a customer has.** An *owner* does everything here. A *member* looks after customers, projects and tickets, but not plans, people of the customers, or the brand. *Read-only* sees all that without files and secrets.
4. **They work in the console** (Q2), with these sections and no others: overview, customers, projects, plans, support, and their brand. Nothing there tells of servers, of other customers, or of the host's plans. The panel stays the place for what is their own.

### Whose thing it is

5. **The contract gets a word for it.** A method can name a reseller, a brand and a ticket, as it names a project today. The check finds out whose that is before the method runs. A person of a reseller may do in their customers and these customers' projects what the reseller's role allows, and nothing in what is the reseller's own customer record: nobody gives themselves places or a larger plan.
6. **Closed until it says so**, as before. Each of the 69 methods either says whose thing it is about, or stays with the staff. A list for resellers names the reseller, or it is refused.
7. **A new kind of stranger in the test.** It calls each method as the owner of a reseller: with things of their customer, of another reseller's customer, of the host's, and with one of each in the same request. Every list is searched for names of the others.
8. **Some of what the staff do stays with the staff**: servers, moves from other servers, reports of others, domains that the host registers, settings, the audit log, and the host's money.

### What they may have

9. **A plan for resellers** says how many customers, how many projects, how much disk space in all, and **how large one project can be**: like one of the host's plans. No plan and no exception of a reseller goes above that, in any number. It also says whether they may have a name of their own.
10. **May they promise more than they have?** The host ticks it in that plan. Without the tick, what all their projects are promised has to fit into the disk space. With it, what they use has to. If it does not, nothing new can be made or made larger. Nothing is taken away, and no site stops for it.
11. **Resellers make plans of their own**, within these limits. They give projects to their customers, or places in which these make projects themselves.
12. **Smaller limits count at once.** If the host makes the largest project smaller, all projects of the reseller get no more than that from then on. What is there already stays, as with every plan.

### Suspending

13. **Two sides can suspend.** What the reseller suspended, they let go on. What the host suspended, only the host does. Both reasons can stand beside each other, as those for bills do.
14. **A reseller who does not pay** loses at first only what they do as a reseller: nothing new, and no changes. Their own projects are suspended as those of any customer are. **Those of their customers go on**, until somebody of the staff suspends them, with one click for all (Q3). The page says how many sites that stops.
    One case is different: a bank says that the owner of the card did not pay, and the reseller is new (ADR-0052). Then what their customers have is suspended at once, too, as whoever paid with a stolen card made these up. It goes on once the staff say that all is well.
15. **A reseller stops being one** only once their customers are somebody else's. The host can take these over, or give them to another reseller.

### Buying it

16. **A product can be a plan for resellers.** Whoever orders it in the shop is a reseller as soon as it is paid. Another plan, more of it, and the end go the ways that are there.
    - Who pays by transfer becomes a reseller when the money is there, as a stranger could do harm with it before. A customer who orders it in the panel is one at once, as they have hosting at once, and pays the bill like any other.
    - A smaller plan has to fit: customers, projects, disk space, their own name, and each project below the largest one. The page says what does not.
    - When it ends, whoever has no customers is no reseller any more. Whoever still has some stays one who changes nothing (decision 14), and the staff get an email: these customers need somebody.
    - As long as a product stands behind it, only the product says which plan they have.
    - **Whoever is new makes no old customers.** As long as a reseller is new, all of their customers are, with less mail (ADR-0052).

### Their name

17. **A reseller can have one brand**, if their plan says so, and look after it: name, look, address for emails, name servers. Their customers belong to it. Without one, they see the host's.
18. **What could harm others is checked more strictly than for the staff.** The address of the panel is taken only when it leads here already, so nobody keeps a name from its owner. The host's relay sends only for the domain of that address. A relay of theirs has to be on the internet, and not in the host's network.

### Tickets

19. **A ticket goes to whoever looks after the customer.** The reseller's people answer under their brand. The host's staff see these tickets under a filter of its own, and are not counted as waiting for them.
    A mailbox of a reseller's that the desk reads is left out for now: with a name of their own, answers by email go to the address of their brand, and without one they arrive in the ticket through the host's mailbox.
20. **Pass it on.** From a ticket, a reseller asks the host. That is a new ticket between the two, with a link to the first. The customer hears nothing of it, and the answer comes from the reseller.

### Many at once

21. **Give many projects or customers to somebody**: tick them in the list, choose who gets them. The page says for each whether it worked, and why not. A customer who has bills from the host stays with the host until these contracts have ended, as nobody can sell what is somebody else's. For the same reason the host sells nothing to a reseller's customer: no order in the shop, and no product, domain or bill by hand. So their people have no rights around what the host sells, whatever their role: they read none of its terms, and leave no card for its bills. Only whoever had something from the host before still reads the old bills. At the address of a reseller there is no shop, and no page to cancel or withdraw.
22. **Resellers from the old server.** A server with cPanel knows whose each account was. After a move, a page lists these names with their projects, and gives them all to the new reseller at once.
23. **Change many domains at once**: an address, or another record, in all zones that somebody ticks, each with its undo. For registered domains the name servers, the lock, and whether they renew.

## Questions (decided as recommended, 2026-12-28)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **Resellers of resellers?** | (a) No. (b) Any depth. | **(a)**. It is what the [plan](../p4-plan.md#10-resellers-l) says. With more levels, each question (who pays, who answers, whose name) has as many answers as levels. Whoever wants to be a host of hosts can have an installation. |
| Q2 | **Where do they work?** | (a) In the console, with what is theirs. (b) In the panel, on pages of their own. | **(a)**. They do what the staff do, so they need the same pages. (b) would make each of them twice. |
| Q3 | **What happens to their customers if they do not pay?** | (a) Nothing by itself: the staff decide. (b) All is suspended with them. | **(a)**. Hundreds of shops would go dark for one bill of somebody whom they pay. The host can do it, and sees what it does. Often it is better to write to these customers and to take them over. |
| Q4 | **May the host's staff see into a reseller's customers?** | (a) Yes, as into all others, and it is in the audit log. (b) Only what the reseller passes on. | **(a)**. The host runs the server, answers to the law, and has to find out who sends spam. With (b) nobody could help when the reseller is on holiday. The reseller's customers should read it in their terms, which the guide says. |

## Pull requests

Each on top of the one before, as before.

1. This design.
2. **Whose thing it is**: resellers in the database and the contract, the check, the test with the new stranger, customers and their people.
3. **What they may have**: plans for resellers, plans of resellers, projects, places, suspending.
4. **The console for resellers**, and giving many at once, also those from an old server.
5. **Their name and their tickets**: a brand, the stricter checks, the desk, passing on.
   In two pull requests: first the name, then the tickets.
6. **In the shop**, and when they do not pay.
   In two pull requests: first what stops a reseller, then the product.
7. **Many domains at once.**
8. **Threat note, guide, browser test, server checks.**

## Not in this slice

- **A shop, bills and taxes of a reseller**: slice 11, with keys for programs of theirs.
- **Help pages and news that a reseller writes.** Their customers read those of the host that somebody ticks for them.
- **Memory and processors shared by all projects of a reseller.** There is no limit for a group of projects on the server yet; the largest project is one, and the number of them.
- **A server for one reseller alone**: with more than one server, P5.

## Consequences

- Each new method for the staff has to say whether resellers can call it. If it says nothing, they cannot.
- What the staff's pages show depends on one more question: is this somebody of the staff, or of a reseller?
- A reseller sees the data of their customers as the host does. Under the GDPR, the host works for the reseller then, and the reseller for the customer. The guide says that this needs a contract.

## Alternatives considered

- **Seventy rights to tick**, as in WHM. Two of its groups give away the server. What a reseller does is one job, and the plan has the numbers.
- **A reseller as a second kind of organisation** beside customers. Then everything that a customer has, such as bills, would have to be built for them again.
- **An installation for each reseller** in a container. Clean, and heavy: a database, an edge and updates for somebody with twelve customers.
