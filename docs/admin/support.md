# Support

Your customers ask you for help in their panel, and you answer in the console, with their projects beside it. A question with its answers is a **ticket** ([ADR-0054](../adr/0054-the-support-desk.md)).

> **Being built.** Asking and answering in the panel and the console are there. Still to come: tickets that customers begin and answer by email, files, saved answers, and what Innkeeper knows about whoever asks.

## What your customers see

Their panel has a page **Help** as soon as they have a project or an account with you. **Ask for help** takes:

- what it is about: *Something does not work*, *Bills and contracts* or *Something else*;
- which project, domain or bill, if it is about one. Domains and bills are for a customer's owners;
- a few words as the subject, and the text.

**What Innkeeper sees by itself stands there at once**: a site of that project that is down, a backup that failed, or that the project is suspended. It says that you see this, too, so many need not write.

**A ticket is read by whoever asked, and by the customer's owners.** Others of the customer's people do not see it. A guest of one project can ask about that one.

They get your answer by email in full, and find it in their panel. The number next to **Help** says how many answers wait for them. They can close a ticket, and say whether it has helped.

## Answering

**Support** in the console has the list. The number next to it says how many wait for you.

| | |
|---|---|
| **What comes first** | Customers whose site is down at this moment. Innkeeper sees that by itself, so nobody has to say how urgent it is. Then whoever has waited longest. You can put a ticket on top, too |
| **Yours** | Those that you look after. Whoever answers first does, until you give the ticket to somebody else |
| **Find** | A number, a customer's name, or words from the texts |

On the page of a ticket:

- **Your answer** goes to whoever asked, by email and in their panel. What you have begun is kept, and the others of your staff see that you have.
- **If somebody writes while you do**, the page says so, and you read it before you send. Nobody answers past anybody else.
- **Write a note…** is for you and your staff. It has a colour of its own, and no email has it.
- **Send, and close it** says in the email that you think that it is done, and how it goes on if it is not.

Addresses in what a customer writes cannot be clicked. Copy them if you have to, and look twice: whoever writes to you may want you to open something.

**Write to a customer…** begins a ticket yourself, such as after a call. Their owners get it.

## By itself

- A ticket that waits for a customer for 14 days is closed. If they answer within a month, it goes on. After that, a new one begins, which knows the old one.
- Closed tickets are deleted after two years. **Settings of the support**, below the list, changes that to between one and ten years. People write there about themselves, so keep them for no longer than you need them.

There you also turn it off for your customers. What they have asked before stays there for them.

## Who may do what

Owners, system administrators, and the roles *Billing* and *Support* read and answer tickets. Auditors do not see them. Whoever [looks at a customer's panel](customers.md) sees none there either.

Each of your staff chooses under **Your account** which emails they get: new tickets, by what they are about, and what is new in their own. That needs a [relay for emails](setup-and-settings.md).

**Delete it…** removes a ticket for you and for the customer, at once. The [audit log](staff-and-roles.md) keeps its number, and nothing that was written.

Customers find their tickets in the download of what is kept about them, without your notes. If a customer is removed, so are their tickets.
