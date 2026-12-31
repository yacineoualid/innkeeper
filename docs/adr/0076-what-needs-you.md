# 0076. What needs you: one list for each person

- **Status**: Accepted (2026-12-31). The owner has seen the screens and the rules, and said to build them as drawn.
- **Date**: 2026-12-31

## Context

The third slice of the [plan of the new interface](../ui-plan.md). Innkeeper knows of many things that wait for somebody: alerts, advice, tickets, reports, orders, bills that could not be written, warnings of banks, domains, moves and backups. Each stood on a page of its own. Whoever ran a host in the morning opened nine pages to find out that nothing had happened on seven of them. Customers had less to look at, and nobody told them that their card runs out.

The [screens](https://claude.ai/artifact/WjJAayVombpUpargW7mPmF) (private to the owner) show one list, and the rules by which something gets onto it.

## Decision

### What is on it

1. **Only what a click of this person can settle**, and what is worth it today. It is the permission to *change* that counts, and not the one to see: an auditor sees everything and has an empty list. Everything else stays on its own page.
2. **Three parts.** *Now*: it harms somebody at this moment, or somebody waits for an answer. *Today*. *Before it happens*: nothing is wrong yet.

| For the host | Now | Today | Before |
|---|---|---|---|
| Servers | One does not answer, a service does not run, a disk is nearly full | One waits for a restart, or something else that [presses](0041-harmful-files-and-advice.md) | A disk will be full within two weeks |
| Projects | A site does not work, also a customer's. A project of the host is full | A new customer keeps the server busy. No good backup of the last day, or backups that are gone | |
| Tickets | Somebody waits for an answer. A page here was reported | | |
| Money | The service for payments does not work | An order that waits for a yes. A customer who could not be billed. A bank says that a card was stolen, or takes money back. A cancellation or withdrawal that nobody has entered | Cards that run out before the next bill |
| Domains | The internet does not find one | One on its way needs somebody. A certificate, or the registrar | The money at the registrar runs low |
| Moves | | Accounts that are here and not live, that broke off, or that wait for an answer | |

| For a customer | Now | Today | Before |
|---|---|---|---|
| Sites | One does not work | Files that look harmful, a plugin of WordPress that was taken away for a hole. What they brought waits for them | |
| Email | A mailbox takes no more | Somebody cannot send mail for now | A mailbox is nearly full |
| Space | The project is full | | It is nearly full, or will be full within two weeks |
| Bills | One is late, and what it is for is switched off | One is late, or the money for it could not be taken | The card runs out before the next bill |
| Domains | One does not work, or has run out | One does not lead here yet, or somebody has to show whose it is. The registrar waits for them, or the bill for the next year is not paid | One ends within two weeks, and nobody renews it |
| Others | | An answer from the host. Terms to agree to | |

3. **A customer's people** have what their role lets them settle in each customer and project: members and guests what is about projects, and owners the bills, domains and terms besides. Whoever has one project never reads its name, as in the [menu](0075-the-menu.md). A member of the staff who looks at the panel as a customer sees what is about the projects, as everywhere there.
4. **What is only about a customer's own project is the customer's.** The host has what can harm others besides: a site that is down, harmful files, mail that looks like spam, a server that is kept busy.
5. **A reseller's people** have the same list about their customers: sites, tickets, and what is about money if they sell here. They do not read the name of a server.

### In which order, and until when

6. First what is *now*, then *today*, then *before*. In the first two, what harms many comes before what harms one, and that before what is about money. Of the same kind, what waits longest is first. What is still to come is in the order in which it comes.
7. **It goes by itself** once it is settled, whoever did that. Nobody ticks anything off. So nothing of the list is kept: it is worked out each time from what the other parts know.
8. **Many of a kind are one entry**, from the fourth on: *12 websites on fra-1 do not work* is one thing to look at, and not twelve. Tickets and reports are always one entry, as they are answered one after the other.

### What is to come

9. **Something fills up if that is its habit.** From the amount that is used at the same hour of each of the last 14 days, Innkeeper takes the middle one of the slopes between all pairs of days, over two weeks and over the last one, and of these the lower. On at least half of the days there has to be more than on the day before, and at least seven days have to be known. So one large upload or a move that brought much says nothing of tomorrow. What is full within two weeks is told, with the day. It is worked out every ten minutes at most.
10. **A page says what helps, and for how long**: only what Innkeeper can tell or do. Backups that go to a folder on the same disk can go elsewhere. Somebody can ask the customer whose project grew most. A larger disk lasts so many days more for each 100 GB. The drawing had two more steps, which are left out. *Clean up old versions of images* is nothing for anybody to do, because Innkeeper removes them by itself. *Put new projects on another server* comes with [several servers](../p5-plan.md).
11. **A card is told once the next bill is later than its last month.** The next bill is one that is open and not due yet, or the day on which something comes again.
12. **The money at a registrar** is told by the same sum as the [email](0053-domains.md): what the domains cost that have to be renewed within 30 days.

### For customers alone

13. **Whether a domain leads here**, the DNS says: for the main domain of a site that is between an hour and 30 days old, and that has no certificate yet. It gets one as soon as somebody comes by its name. What the DNS does not say within two seconds is not told, and what it says holds for five minutes. A site behind a service such as a CDN can be told wrongly, until the 30 days are over.
14. **A site that answers with an error can go back**: if there is a good backup from the 36 hours before that, the button leads to the backups. For all other troubles, that would help nobody.

Updates of WordPress are not on the list. Nobody tells Innkeeper which of them closes a hole, and there are new ones nearly every week. The page *Sites* has them, and the list has what was taken away for a hole.

### Later

15. **"Remind me later" is for one person alone.** Their colleagues still see it. It comes back tomorrow, on Monday or in a week, at eight in the morning where they are. What is *now* comes back within an hour.
16. **It comes back before that if it gets worse**: if it presses more than when it was put away, or if there is more of it, such as one more customer who waits.
17. [Putting an advice away](0041-harmful-files-and-advice.md) is something else. It says that somebody has decided, with a reason, for everybody and for a year. What was put away there does not get onto the list.

### The numbers in the menu

18. **They add up what is on the list**, by the page where each thing is settled. So they never say something else. What somebody has put away is not in them. For whoever has several projects, what waits in another one is beside its name at the top of the menu.

## Consequences

- There is one more table, with what people have put away, and nothing else to keep in step.
- Each look at a page asks the list anew, and so does each change that somebody makes on it. Besides that, it is asked once a minute. It reads only what is open. With 2,000 customers, 4,000 sites, 24,000 bills and 15 days of numbers by the hour, it took 18 ms for the owner of the host and 14 ms for a customer in the development container. Once in ten minutes, when the forecasts are worked out, it took 154 ms.
- Whoever adds a new kind of thing that waits adds a source, with the permission that it takes to settle it. If it is forgotten, it is missing here: the page of the thing still has it.
- The emails about alerts, orders and so on stay as they are. The list is for whoever is there.
- The texts are in English, as those of the advice are. They become part of the panel's languages with [P7](../02-development-plan.md).

## Alternatives considered

- **A line through all of the points** (least squares). One day on which much came bends it for two weeks.
- **A table of tasks, filled by each part of Innkeeper.** It is quick to read, and wrong as soon as one part forgets to take something off. A list that says *An order waits* after somebody has accepted it is worse than none.
- **All of it for everybody.** A person of the support cannot restart a server. A lamp that one cannot put out is soon no lamp.
- **Taking a thing**, so that others see that somebody is on it. Tickets have that already. For the rest, it is a tool for larger teams than those that we know. It can come later.
- **One list with everything lit.** On a busy day, that is a yellow page. On the list, only *now* is lit whole, and the others have a small lamp. The first page has the first three, and these are lit.
