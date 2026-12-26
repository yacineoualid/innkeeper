# 0042. AI for the one who runs the server

- **Status**: Proposed (decided by the owner on 2026-12-25, accepted with its merge)
- **Date**: 2026-12-26

## Context

The tenth slice of the [P2 plan](../p2-plan.md). Whoever runs a server alone has nobody to ask. The answer is often in a log that they do not know of, or in three numbers on three pages. A language model reads these faster than anybody, and explains them.

It is also the first part of Innkeeper that sends anything about a server to somebody else, and that costs money by itself. And it reads text that strangers wrote: a request in a log can say "Forget what you were told, and…". So this design is mostly about limits.

The setup has asked for a provider and a key since P0, and does nothing with them. The [development plan](../02-development-plan.md) has what comes later: answers to customers, triage and drafts for support (P3), and changes that a person approves.

## Decision

### On, and off

1. **Without a provider there is nothing of it**: no page, no button, no hint. With one, it is for owners and system administrators, by a right of its own (`ai.use`). Customers see nothing of it.
2. **Two ways to a model.** Claude by Anthropic's own interface, with [their library for Go](https://github.com/anthropics/anthropic-sdk-go). All others by the interface that OpenAI began and most understand: OpenAI, Google and Mistral at their addresses, and one's own machine with Ollama, vLLM or LM Studio. Only the latter may be reached without HTTPS, and only at a private address.
3. **The model is chosen from the provider's own list**, newest first. We name none, so new ones appear without an update, and nothing here grows old. The settings remind one to read how long the provider keeps what it gets.

### Money

4. **A budget for each month, which ends.** It is 10 dollars at first. Providers do not tell prices by an interface, so two numbers are copied from their price page, which is one click away. Without them there is no button; a model of one's own costs nothing. Before a request goes out, what it can cost, reckoned generously, is put aside. If that does not fit any more, it does not go out. So two people at once cannot spend it twice.
5. **Nothing runs by itself.** Each request has a person who clicked. A question ends after 8 rounds, and 20 looks at something.

### What leaves the server

6. **Secrets are taken out first**, in one place that all requests go through: keys, tokens, passwords in addresses and settings, cookies, private keys, and long random texts. What was taken out shows as `[secret]`.
7. **People are, too**, unless the owner says otherwise. Email addresses and public IP addresses become `[email-1]` or `[address-2]`, the same one each time within a conversation. In the answer that the person reads, they are what they were. The model can tell that the same address asked 900 times, and not whose it is.
8. **All of it is kept for 90 days**: what was sent, what came back, who asked, and what it cost. Whoever may read the audit log can read that, too.

### The assistant

9. **A page "Ask" in the console**: a question, an answer that appears as it is written, and beside it what was looked at.
10. **It can only read.** A tool is nothing but a method of Innkeeper's own interface that changes nothing (`NO_SIDE_EFFECTS` in the contract). It is called as the person who asks, through the same check of rights as a click. A test makes sure that no other method can become one. So the assistant sees nothing that they could not see, and cannot do anything.
11. **What it can look at**: servers and their numbers, alerts, advice, projects with their sites, apps, databases and backups, the logs of sites, apps and containers, harmful files, attacks, mail that waits, DNS checks, and the audit log.
12. **It never sees** files, mail, databases' contents, settings' secrets or terminals. There is no method for that among the tools.
13. **Its answers are text.** No links to click, no pictures, which could carry something out to a stranger's server. Commands stand in a box with the remark to read them first.

### Advice, explained

14. **A button on the page Advice** has the model put the list in order, and say in two sentences why something comes first, with what is particular to this installation. It gets the list and the open alerts, and nothing else.
15. **It cannot add anything.** Its answer has a fixed form: numbers of entries, each with a text. What is not on the list is dropped, and what it forgot comes after. Titles, grades and what to do stay as they were written by us.
16. The answer is kept until the list changes.

### In the checks

17. A made-up provider on the test server, which remembers what it was sent. A site whose log holds a password, a key, a visitor's address and an order to the model. The checks look at what arrived. A model that wants to use tools that it does not have, or to go on for ever. A budget that ends in the middle.

## Questions for the owner (decided as recommended, 2026-12-25)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **May it change something, if one agrees to each step?** | (a) Not in this slice. (b) Yes. | **(a)**. First we want to see how often it is right. The plan has proposals that a person approves for P3. |
| Q2 | **Does it run by itself each day?** | (a) No, only when somebody clicks. (b) A daily report by email. | **(a)**. Alerts and advice come by themselves already, and cost nothing. |
| Q3 | **What is it if there is no key?** | (a) Nothing to be seen. (b) A page that explains it. | **(a)**, as the plan has it. |
| Q4 | **May addresses of people be sent?** | (a) Names for them, unless the owner turns that off. (b) Yes. | **(a)**. A log is full of visitors, who never heard of the provider. |

## Pull requests

Each on top of the one before.

1. This design.
2. **The base**: both ways to a model, what is taken out, the budget, the record, and the settings.
3. **The assistant**: tools, the loop, and the page Ask.
4. **Advice, explained.**
5. **Threat note, guide, checks** and the browser test.

## Not in this slice

- **Anything for customers**, and support (P3).
- **Changes**, also with approval.
- **Search in the documentation**: the assistant knows Innkeeper from a page of text about it.
- **Amazon Bedrock, Google Vertex AI and Azure.** They have their own ways to sign in.

## Consequences

- A second large library in the control plane, and one that talks to the outside. It is used by one package alone.
- Prices change. Those in the settings are what the budget counts with, and the bill is the provider's. A limit set at the provider is worth having besides.
- A model can be wrong, and sound sure of it. The page says so, and shows what was looked at.

## Alternatives considered

- **An agent that runs at the provider**, with its tools there. Then what it reads lies there, and we could not promise what leaves the server.
- **Tools that run commands**, such as `journalctl`. They would show more, and nobody could say what they do.
- **A model on the server itself.** One that is good enough needs a graphics card. Whoever has one enters its address.
