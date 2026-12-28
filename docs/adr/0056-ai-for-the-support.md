# 0056. AI for the support

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P3 on 2026-12-26
- **Date**: 2026-12-28

## Context

The twelfth slice of the [P3 plan](../p3-plan.md#12-ai-for-support-m). Most answers to customers say what stands somewhere already: in a [help page](0055-answers-before-the-question.md), on the project's own page, in the last lines of a log. Finding it takes longer than writing it down. A language model reads all of that in seconds, and writes in the customer's language.

[P2 brought the way to a model](0042-ai-for-the-one-who-runs-the-server.md): secrets and addresses are taken out, there is a budget for each month, all that goes out is written down, and the assistant only reads. That was for whoever runs the server, about logs. This is about people: **what customers wrote goes to somebody else**, and what comes back goes to customers.

### What went wrong with others

A ticket is written by a stranger, and a model does what texts tell it. In 2025, researchers [showed what follows from that](https://simonwillison.net/2025/Jul/6/supabase-mcp-lethal-trifecta/): they wrote a support ticket with orders for the program of the staff that would read it. That program could read the whole database, and could answer in the ticket. So it put others' secrets into the answer. It takes three things together: a stranger's text, something secret, and a way out. A support desk has the first and the third by its nature. **So the second must not be there.**

### What the rules want

- **Data of customers may go to a provider only with a contract** about that (Article 28 of the GDPR), and the host's privacy notice has to say so. Neither is something that Innkeeper can do for a host. It can ask before it is turned on.
- **People must know that they speak with a machine** ([Article 50](https://artificialintelligenceact.eu/article/50/) of the EU's AI Act, since 2 August 2026), unless that is obvious. A text that a person has read and sends as their own is no conversation with a machine. Names for a domain that a model suggests to a visitor are, so they say so.

## Decision

### On, and off

1. **Off at first, also where there is a provider.** The settings for AI have three switches: *drafts and summaries at the support desk*, *a first look at each new ticket*, *names for a domain in the shop*. To turn on one of the first two, an owner or system administrator confirms two sentences with their passkey: that they have a contract with this provider about data of customers, and that their privacy notice names it. If they choose another provider, both are off again.
2. **For whoever answers tickets.** The desk's right to answer is enough. They get neither the page *Ask* nor the settings. The [record of what was sent](0042-ai-for-the-one-who-runs-the-server.md) stays for those who may read the audit log. For what was sent about a ticket, they have to be somebody who reads tickets, too: an auditor is not.

### What a draft may know

3. **Nothing that this customer could not read themselves** (Q2): the messages of the ticket that they see, the host's help pages and saved answers, the status page, and what their own panel shows. Notes of the staff, other customers, prices of others and the servers are not among it, so no text can get them out.
4. **It looks through the eyes of whoever reads the answer.** Each look is a call as in *See their panel* ([ADR-0034](0034-customers.md)): without the staff's rights, with those of somebody who only reads there. The control plane checks that for each call, and not the model. As with every look, the customer can read in their panel that there was one, and for which ticket. If one of those who get the answer is only let into one project, it is a look at that project alone.
5. **If nobody knows who wrote**, there is no look at all. The draft has the messages, and what a stranger can read.
6. **Never**: what those are called who take part (they get other names, as [addresses do](0042-ai-for-the-one-who-runs-the-server.md), unless the owner says otherwise), what was sent as a secret, files and pictures (their names only), and what the [assistant never sees](0042-ai-for-the-one-who-runs-the-server.md).

### Drafts

7. **A button beside the answer, *Draft an answer*.** The text appears in the field in which the staff write. What somebody has written there before, such as "no, but kindly", says what the answer is to be. A person reads it, changes it, and sends it. Nothing is ever sent by itself.
8. **Beside it stands what the model looked at**, which help pages it used, and what it would tell the staff and not the customer, such as "the log shows an error that I do not know". If it does not know enough, it says so there, and the draft asks the customer for what is missing.
9. **Addresses in a draft are checked by us.** Those of the host's own pages, of the customer's domains and from the customer's messages may stand there. At any other, the page says *Check this address before you send it*.
10. **How the host writes** is a text in the settings: whether they say "du", how they greet, what they never promise. The draft is in the language of the last message.
11. **We count how good it is**: whether a draft was sent as it was, changed a little, changed a lot, or thrown away. The settings show it. It is the first number that we have about how often a model is right.
12. **A help page out of an answer.** Where the staff make a page of an answer of theirs ([ADR-0055](0055-answers-before-the-question.md), decision 7), the model can put it in general terms: without names, for everybody with that question. It is a draft of a page, and a person publishes it.

### A first look at new tickets

13. **If it is on, each new ticket is read once by itself** (Q1), within a minute. It gets one line that says what it is about, the language, what kind of question it is, and whether it *sounds urgent*, with the words that sound so.
14. **It decides nothing.** The order of the list stays that of [facts](0054-the-support-desk.md): a site that is down stands on top, and not who writes "urgent". No ticket is put aside, closed or given to somebody. The kind of question is a suggestion that takes a click.
15. **A long ticket has a summary**, with a click: what was asked, what was tried, what is open. It is in English, whatever language the ticket has. It is kept until somebody writes again.

### Mends that a person agrees to

16. **The assistant can propose a few steps** (Q3), on its page and at a ticket: start an app, a worker or a container app anew; empty a site's page cache; lift a ban of an address; make a backup now. All of them lose nothing, and can be done again.
17. **It proposes, and does nothing.** A proposal is a name from our list and an ID. The page shows it in our own words, with the names that Innkeeper knows for that ID, and a button. The click is the staff's own, with their rights, as if they had gone to that page. The audit log says that it was proposed.
18. **For a draft**, the look at the customer's panel cannot change anything in any case. Proposals there are for the staff, and never in the text for the customer.

### Names for a domain, in the shop

19. **Whoever finds nothing free can say what their site is about**, in at most 100 characters, and gets up to twelve names (Q4). Innkeeper asks the registrar which are free, and shows those with their prices.
20. **What comes back can only be names**: letters, digits and hyphens, with endings that the host sells. All else is dropped, so nobody can have the shop say something. It says *Suggested by a language model*.
21. **It has limits against strangers**: a few times an hour for each address, and a number for all together each day.

### Money

22. **What runs without a click of the staff has a share of its own** of the month's budget: the first look, and the names. It is 3 of the 10 dollars at first. If it is used up, new tickets have no first line, and the shop suggests no names. Drafts and the assistant go on.

### What is kept

23. **What was sent about a ticket goes with the ticket.** The record is kept for 90 days, or until the ticket or the customer is deleted. What it cost stays, without a word of it. **What visitors of the shop say about their site is written down nowhere**, as what they [look for there](0053-domains.md) is not either.

## Questions for the owner (decided as recommended, 2026-12-28)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **Is each new ticket read by itself?** | (a) If the host turns that on. (b) Only with a click. | **(a)**. A list in which each line says what it is about is worth most before anybody opens one. P2 had nothing run by itself, for the money and for what leaves the server. Here both have a limit: a share of the budget, and a switch with two confirmations. |
| Q2 | **What may a draft know?** | (a) What this customer could read themselves. (b) All that the staff see. | **(a)**. With (b), a draft would be better at times, as it could know that the whole server is slow. But then a ticket could ask for what others wrote. What concerns many is on the status page, which it reads. |
| Q3 | **May it mend something?** | (a) It proposes one of a few steps that lose nothing, and a person clicks. (b) Not yet. (c) Everything that whoever asks may do. | **(a)**. Between knowing that a worker has stopped and starting it lie five clicks today. (c) would make each mistake of a model one click away from a loss. |
| Q4 | **Do names for a domain come from a model?** | (a) If the host turns that on. (b) From fixed rules, such as "my" and "shop" around the word. | **(a)**. Rules give names that nobody wants. The input is short, and what comes back can only be names, so there is little to break. |
| Q5 | **Does an answer say that a model drafted it?** | (a) No: a person has read it and stands for it. The privacy notice says that a model helps. (b) A line under each. | **(a)**. That is what the law asks for, and a line under what somebody has written anew would be false. |

## How

- `internal/ai` stays the only package that speaks with a provider, and `question.ask` the only way out. It gets the desk's parts: `desk.go` (what goes along, drafts, summaries), `sort.go` (the first look), `mends.go` and `names.go`.
- **The looks as the customer** are those of `looks.go` of which the panel has the method, called with the header of a look. A test goes through all of them with a customer's rights, and through each method of the staff, which must refuse.
- The contract is `innkeeper.ai.v1.DeskAiService`. Names for a domain are a method of the shop.
- Tables: `ai_tickets` (the first line, the summary, and up to which message), and new columns in `ai_settings` and `ai_questions`.
- **The checks have no model.** The made-up provider of P2 learns to answer as one that a ticket has turned: it asks for others' projects, writes strange addresses, wants to send. The browser test looks at what it got, and at what the staff see.
- Whether real models write good drafts, nobody has tried. [`test/ai`](../../test/ai/README.md) has twenty made-up tickets with what a good answer has and must not have, to be run with one's own key: `make try-ai`.

## Pull requests

1. This decision.
2. **The base**: switches, the share of the budget, seeing as the customer, what is kept.
3. **Drafts**, with what the model looked at, the check of addresses, and the count.
4. **A first look, summaries**, and help pages out of answers.
5. **Mends.**
6. **Names for a domain.**
7. Threat note, guide, browser test, server checks.

## Not in this slice

- **A program that answers customers by itself**, in the panel or by email. First we want to see the numbers of decision 11.
- **Learning from old tickets.** They are others' letters. What is good in them becomes a help page.
- **Sorting out spam.** The mailbox's own server does that, and a model that decides who is heard is not what we want.

## Consequences

- A host who turns this on has a new firm that sees what customers write. Data that a customer deletes here is gone here. How long the provider keeps it, stands in their contract.
- With a model of one's own on the host's machine, nothing leaves it, and both sentences are easy to say.
- Drafts sound sure, also where they are wrong. Whoever answers a hundred tickets a day will send some unread. The count shows drafts that go out unchanged, and the guide says what that can mean.
