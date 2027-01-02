# 0083. The host's day: all customers at a glance, and putting it right from the ticket

- **Status**: Accepted (2027-01-01). The owner asked for all the slices that are left to be drawn and then built, without waiting for a look in between. The screens are on the canvas.
- **Date**: 2027-01-01

## Context

Whoever runs a host opens three pages forty times a day: the overview, the tickets and a customer. The overview had the list of what waits ([ADR-0076](0076-what-needs-you.md)), and below it six boxes that are empty on most days. A ticket was a page of its own, away from the list. What Innkeeper knows of the trouble stood beside it, to be read: to put the site right, one went to the project, its backups, and the right night. The list of customers had their names and how many projects they have. A customer's page was fifteen boxes, one below the other.

Some questions had no answer on any page. Who of my 214 customers owes me something? Who of them has a site that is down? What do I have to know before I call this one?

## Decision

1. **The overview has what waits, four numbers, the servers, what was paid month by month, and who is new.** The numbers are those of their own pages: what comes in each month, new customers and those who left, what is owed, and how long the first answer takes. Each stands there only for those who may read it, and leads to its page. What was in the boxes is in the list of what waits. The steps of the beginning stand there until the last one is done.
2. **How busy and how full the servers are comes in one answer** (`MonitorService.ListServerLoads`): the last minute that each told, and its processors over ten minutes, as one minute says little. One that has said nothing for two days has no numbers, and not old ones.
3. **The list of customers says of each what they have, what they pay and owe, and whether somebody has to look after them** (`FindService.GlanceAtCustomers`). Those with trouble come first.
   - It is worked out whose customers somebody sees before the first query, by the same code as in the search ([ADR-0080](0080-find-or-do.md)). Money is for those who may read what is sold, tickets for those who may read them.
   - **What a customer pays a month is as the last night wrote it down** ([ADR-0058](0058-the-numbers-the-exit-check-of-p3-and-v0.3.md)), without what has ended since, and with what came since. To work it out anew for everybody takes a look at the deal with each. So a price that changed today is in the list tomorrow. The customer's own page has it at once.
   - It is all of them in one answer, as the list of their names is. With 2,000 customers and 48,000 bills it took about 0.2 seconds on the machine on which we build.
4. **A customer has one note, for all who look after them.** It is on their page and beside each of their tickets.
   - It is for what one has to know before one writes or calls. What belongs to one question stays a note in that ticket.
   - The host's staff and a reseller's people each have their own, and neither reads that of the other. The customer does not see it in their panel.
   - **It is about a person, so they may ask what it says.** The page says so where one writes it. It has up to 2,000 characters, the log only says that somebody changed it, and it goes with the customer.
   - It is not in the file with their data that somebody downloads by themselves, as the notes in tickets are not: others may stand in it, so the host reads it first. The guide says that it belongs to what they give to whoever asks.
   - Whoever may answer tickets may write it. Auditors read neither.
5. **The tickets are one page**: the list, one conversation, and who asks, beside each other. On a phone each is a page of its own. The addresses stay. What is set once, such as mailboxes, saved answers and how long tickets are kept, is on a page behind the list.
6. **What Innkeeper found stands above the answer, with what puts it right.** That is the way back which customers have since [ADR-0079](0079-pictures-of-sites.md): the last copy from before the trouble, with the list of what is lost by it. Whoever may manage projects can take it from the ticket.
   - Nothing happens without the window that says what is lost. Somebody may have ordered something since.
   - It is a note in the ticket, and the customer reads under *Lately* that the host did it, as with everything that the host does in a project.
   - Nothing is written to the customer by itself.
7. **After an answer, the next ticket that waits opens.** Whoever wants to stay goes back with one click.

## Consequences

- The first pull request has what the server learns. The pages come with the next ones.
- A new table, `customer_notes`. A customer who goes from the host to a reseller, or back, keeps both notes, each for its side.
- The list does not count what a customer pays once, and does not say what they paid in all. That is on their page.

## Alternatives considered

- **A page of customers that the server sorts and cuts into parts.** The browser has all names already, for the search and for choosing. 2,000 rows more are small, and everything can be sorted at once.
- **What a customer pays, worked out for the list each time.** With 2,000 customers, that is some ten thousand questions to the database for each look.
- **Several notes, with a history.** It would grow into a file on a person that nobody reads to the end. One note is changed when it is wrong.
- **Showing the note to the customer's host as well if a reseller wrote it.** The reseller's people would write nothing in it, or write something else.
- **Putting a site right without asking**, when it broke right after an update. That is slice 2 of [P6](../p6-plan.md), which tries the update on a copy first.
