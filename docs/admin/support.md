# Support

Your customers ask you for help in their panel, and you answer in the console, with their projects beside it. A question with its answers is a **ticket** ([ADR-0054](../adr/0054-the-support-desk.md)).

What many ask can be a [help page](help-pages.md), so that they need not ask. What could go wrong with the desk, and what stands against that, is in the [threat note](../security/threat-note-support.md).

## What your customers see

Their panel has a page **Help** as soon as they have a project or an account with you. It begins with one field: *What is it about?* **Up to three [help pages](help-pages.md) that fit stand under it** while they write. They open in a new tab, and what was written stays.

Who finds nothing goes on with **Ask**, and types nothing twice: what is in the field is the subject. Then they give:

- what happened;
- what kind of question it is: *Something does not work*, *Bills and contracts* or *Something else*;
- which project, domain or bill, if it is about one. Domains and bills are for a customer's owners;
- [files](#files), such as a picture of the screen, which can be pasted into the text;
- **something secret**, such as a password of the hoster that they come from. It has a field of its own.

**What Innkeeper sees by itself stands there at once**: a site of that project that is down, a backup that failed, or that the project is suspended. It says that you see this, too, so many need not write.

**A ticket is read by whoever asked, and by the customer's owners.** Others of the customer's people do not see it. A guest of one project can ask about that one.

They get your answer by email in full, and find it in their panel, where question and answers stand like messages on a phone. **What you name in an answer is a click away for them**: write "Let somebody in", "Add a mailbox" or "Give another card" as the panel calls it, and it stands beside the answer, with the way there. If you have connected a [mailbox](#by-email), they can answer that email, too. The number next to **Help** says how many answers wait for them. They can say that it is solved, which closes the ticket, and whether it has helped.

Beside that, the page says whether others have the same trouble, as far as your [status page](status-page.md) knows it, and has your latest [news](news.md), your help pages, and the address to which they can write.

## Answering

**Tickets** in the console has the list, the conversation and who asks beside each other. The number next to it says how many wait for you. The first one that waits is open at once. On a phone, each is a page of its own.

| | |
|---|---|
| **What comes first** | Customers whose site is down at this moment. Innkeeper sees that by itself, so nobody has to say how urgent it is. Then whoever has waited longest. You can put a ticket on top, too |
| **Yours** | Those that you look after. Whoever answers first does, until you give the ticket to somebody else |
| **Find** | A number, a customer's name, or words from the texts. It looks through all tickets, and not only through those that wait |

What waits is lit, with for how long. Below the list are **All**, **Closed**, and what was [set aside](#what-is-in-no-ticket).

In a ticket:

- **Your answer** goes to whoever asked, by email and in their panel. What you have begun is kept, and the others of your staff see that you have.
- **If somebody writes while you do**, the page says so, and you read it before you send. Nobody answers past anybody else.
- **Only for the staff**, above the field, makes it a note for you and your staff. It looks different, and no email has it.
- **After an answer, the next one that waits opens**, if nobody else looks after it. *Back to it* leads to the one that you have answered.
- **Send, and close it** says in the email that you think that it is done, and how it goes on if it is not.

**Something secret** that came with a message is sealed. You read it with a click, and the [audit log](staff-and-roles.md) says who did. It is erased as soon as the ticket is closed, however that happens. So ask for no passwords in the text, where they would stay for years.

Addresses in what a customer writes cannot be clicked. Copy them if you have to, and look twice: whoever writes to you may want you to open something.

**Take it** says that you look after it. The dots beside it have what you need rarely: giving it to somebody else, what it is about, putting it on top, closing it without a word, and deleting it.

**Write to a customer** begins a ticket yourself, such as after a call. Their owners get it.

### What Innkeeper found

Above your answer stands what is wrong with what they have: sites that do not work, their server, limits, mail that was stopped, backups, and scheduled jobs. For the jobs, Innkeeper asks their server. If that does not answer, the page says so. Below it is what went wrong in the last day, and is over.

**If one of their sites does not work, it can be put right from there.** The page says what was done shortly before, such as an update. **Put last night's version back…** takes the last copy from before the trouble, and not simply the newest one. A window says first what is lost by it: what came in since then, such as orders and comments, is gone from the site. **So ask them first, if somebody may have ordered since.** How it is now is kept for a week, so you can come back from there.

- It goes on by itself, and the ticket says how far it is. Once the site answers again, it says so, too.
- The ticket gets a note, for the others of your staff. The customer gets no email about it: that is up to your answer. They read under [What happened lately](first-pages.md) that you did it.
- Owners and system administrators can do that. The role *Support* sees what is wrong, and the way to the site.

### Who asks

So that nobody has to ask what you know already, there stand beside the conversation

- who they are, and since when they are a customer;
- their projects with their plan, and why one is suspended;
- their domains, and bills that are late. Only those who may see bills see the sums, too;
- [your note](customers.md#a-note-for-all-of-you) about them;
- what they asked before.

If nobody knows yet whose a ticket is, there are only the other tickets from the same address.

**See what they see** shows their panel as they see it, with the ticket as the reason. It is the [same look](customers.md#see-what-a-customer-sees) as from the customer's page: you can change nothing, it ends after an hour, and they can read that you were there. *Back to the console* leads to the ticket.

### Answers that you write often

**How it works here**, above the list, has your **saved answers**. Each has a name and a language, and can have these words in it:

| In the answer | What the customer reads |
|---|---|
| `{name}` | The name of whoever asked |
| `{customer}` | The customer's name |
| `{number}` | The ticket's number |
| `{project}` | The project that the ticket is about |

In a ticket, **A saved answer**, under the field, adds one to what you write, and you change there what does not fit. Those in the customer's language come first. If something is not known, such as the project of a question about a bill, the word stays, and the page says so.

**A help page** adds the title and the address of one of your [help pages](help-pages.md). The other way round, **Make it a help page…** under an answer of yours begins a new page with it, as others may need it, too. What the customer wrote is not in it. Take out names, and what is true for this customer only.

### Several tickets at once

**Several at once** gives the same answer in up to a hundred tickets, such as after a server was away. Tick them in the list. Each customer gets the answer as their own, and hears nothing of the others. If somebody has written in one of them since you ticked it, that one gets no answer: yours waits there as your draft, and you read first what is new. If a word such as `{project}` cannot be put in for one of them, nobody gets anything, and the page says which one it is.

**Put it into another one…**, behind the dots, joins two tickets of the same customer, or two that the same address wrote. All that was written is in one of them then, in the order in which it was written. The old number, its links, and answers to its emails lead there. Whoever takes part in one of the two reads both, so look first whether that is all right. It cannot be undone.

## With a language model

A language model can help whoever answers, if you turn that on ([ADR-0056](../adr/0056-ai-for-the-support.md)). **It sends nothing, and decides nothing.** You need a [provider and a model](assistant.md#set-it-up) first.

> **We have not seen how good real models are at this.** All of it was tried with made-up ones. Begin with a few tickets, and read each draft. The settings count how many you could send as they were.

### Turn it on

**Settings, AI**, **AI for your customers**, **Change**. It asks you to confirm two sentences, as what your customers write then goes to that provider:

- that you have a **contract** with the provider about your customers' data. Most have one on their website, called *data processing addendum* or *Auftragsverarbeitungsvertrag*;
- that your **privacy notice** says so. What belongs there, a lawyer can tell you.

With a model on a machine of your own, nothing leaves your network. If you choose another provider, all of this is off until you confirm both again.

### Drafts

**Draft it for me** stands under the field for your answer. If you have written something there, such as *no, but kindly*, it says **Make an answer of this**. The draft comes into the field. You read it, change it, and send it. **Put back what I had written** undoes it.

Beside it stand

- **For you alone**: what the model would tell you and not the customer, such as what it is not sure of;
- **Check before you send it where this leads**: addresses in the draft that are neither yours nor the customer's, and that nobody named before. A ticket can have a model write anything, also a link to a thief;
- **what it looked at**, with all that it saw;
- sometimes **a step**, such as *Start the worker mail of the project shop anew*. It happens only if you click **Do it**, and you need the right for it. The role *Support* does not have it.

**The model knows nothing that the customer could not see themselves**: what you wrote to each other, your saved answers and help pages, your status page, and their own panel. It sees no notes, no other customers and no servers. So a ticket cannot get out of it what is none of the writer's business. They can read in their panel, under **People**, that a model looked, and for which ticket.

If nobody knows whose a ticket is, it has only what everybody can read.

In the settings you can say **how you write to customers**: whether you say *du*, how you greet, what you never promise.

### New tickets, and long ones

- **Read each new ticket** writes a line under each in the list: what it is about, in which language, and which words sound urgent. The order of the list stays, and nothing is put aside. It costs a little for each ticket, and has a limit of its own in the settings.
- **Sum it up**, at a ticket with five messages or more, says what they want, what was done, and what is open. Your notes are not in it.
- **Make it a help page…** can put your answer in general terms, in English or German. Read it before you publish it: where it says `[person-1]`, somebody stood who does not belong there.

### What is sent, and kept

Passwords and keys are taken out, and names, email and IP addresses of those who take part get other names, as for [the assistant](assistant.md#what-leaves-your-server). Files do not go along. What was sent stands under **Settings → What happened** for 90 days, for those who may read tickets, too. It goes with the ticket if you delete that.

## By email

Many write an email before they look for a page. **Tickets → How it works here → Emails to your support** connects a mailbox. Innkeeper looks into it once a minute, and makes a ticket of each email. Your answers go out through your [relay](setup-and-settings.md#email-relay), and what people answer arrives in the same ticket. Somebody can do all of it by email, and never sign in.

The address stands at the foot of your [shop](shop.md) and on your customers' page **Help**.

### Connecting a mailbox

1. Make a mailbox for it, such as `help@example.com`. **Take one that nobody uses for themselves**: everything in it becomes a ticket, and Innkeeper deletes there what it has taken in after 30 days.
2. Choose **Connect a mailbox…**, and enter its address, its server for POP3 and its password. The password is kept sealed.
3. Innkeeper signs in there at once, and sends an email to the address. As soon as that has arrived, the page says **Works**. Then both ways do.

What is in the mailbox already is left alone.

| Where the mailbox is | |
|---|---|
| [On your own server](mail.md) | The name of your mail server, port 995, and the password of the mailbox |
| At a hoster or a mail provider | Look for *POP3* in its instructions. The connection has to be encrypted, or Innkeeper does not send the password |
| Google | It takes an [app password](https://support.google.com/accounts/answer/185833), and POP has to be turned on in the mailbox's settings. We have not tried that yet |
| Microsoft 365 | It takes no passwords any more, so this does not work. Have it pass the emails on to a mailbox elsewhere |

You can connect several, each for one of the three subjects. If one cannot be read for an hour, those of your staff who want emails about servers get one.

### Who wrote it

**Anybody can write any address into an email.** Innkeeper does not believe it. Most providers sign what their customers send, and Innkeeper checks that signature.

| What stands there | What it means |
|---|---|
| Nothing | It is from that address. If it is one of your customers' and they have confirmed it, the ticket is theirs, and in their panel |
| *We do not know whether this is from …* | No provider vouches for it. The ticket is in nobody's panel |
| *The customer does not see this* | It is in a customer's ticket, and from somebody who takes no part in it |

For a ticket of nobody's, **Whose is it?** asks you. **Make sure first**, such as with a call to a number that you know: whoever wants to get into somebody's account writes with that person's address. Give nobody a password or a new address because of an email, however urgent it is.

Answers go to whoever wrote, and to nobody who stands in *Cc*. **Answer to somebody else, too…**, behind the dots, adds an address.

### What Innkeeper makes of an email

- **Its words.** Behind a link in it stands where it really leads. Pictures from elsewhere are not shown: they would tell the sender that you read it.
- What it repeats from before is folded away.
- Its [files](#files) are in the ticket, as far as they are taken.
- **Save the whole email** gives you the email as it came, for 30 days, also with what was not taken. Open nothing that you did not expect.

### What is in no ticket

**Set aside**, below the list, has:

- what the mailbox's server takes for **spam**;
- what is more than 20 emails an hour from one address, or more than 100 new questions an hour of strangers together;
- what does not say who wrote it.

You can make a ticket of one, or refuse its sender from then on, also with a whole domain. After 30 days, all of it is deleted.

Out-of-office answers go nowhere. If an answer of yours did not arrive, the ticket says so in a note.

## Files

A message can have ten files, of 10 MB each and 25 MB together.

**What a computer runs or opens as a page is not taken**: programs, scripts, web pages, images of disks, Office files with macros, and archives that nobody can look into, such as those with a password. Innkeeper looks at what is in a file, and not only at its name, and into ZIP and TAR archives. The ticket says what is missing. Whoever wants to show you the files of a site leaves them in the project, and writes where.

**Pictures are drawn anew**, and shown in the ticket. What was hidden in the file is gone from what you see, such as where a photo was taken. All else can only be saved.

**With a scanner for viruses**, nobody can have a file before it has looked. That takes about a minute. A harmful one is deleted, and the ticket says so. If it came by email, the whole email still has it, for its 30 days. It is the same scanner as for [your projects' files](harmful-files.md), which you turn on for a server with 4 GB of memory. Without one, each file says that nobody has looked. No scanner knows everything: be careful with files that you did not expect.

Your answers can have files, too. They go along with the email, up to 15 MB together. Larger ones are in the panel. Somebody without an account can only have what fits.

Files are in Innkeeper's database, and so in [its backups](backups.md). **Settings of the support** says how much they take. They are deleted half a year after their ticket was closed.

## By itself

- A ticket that waits for a customer for 14 days is closed. If they answer within a month, it goes on. After that, a new one begins, which knows the old one.
- Closed tickets are deleted after two years. **Settings of the support**, under **How it works here**, changes that to between one and ten years. People write there about themselves, so keep them for no longer than you need them.

There you also turn it off for your customers. What they have asked before stays there for them.

## Who may do what

Owners, system administrators, and the roles *Billing* and *Support* read and answer tickets. Auditors do not see them. Whoever [looks at a customer's panel](customers.md) sees none there either.

Each of your staff chooses under **Your account** which emails they get: new tickets, by what they are about, and what is new in their own. That needs a [relay for emails](setup-and-settings.md).

**Delete it…**, behind the dots, removes a ticket for you and for the customer, at once, with the emails that belong to it. In the mailbox, they stay until their 30 days are over. The [audit log](staff-and-roles.md) keeps its number, and nothing that was written.

Customers find their tickets in the download of what is kept about them, without your notes. If a customer is removed, so are their tickets.
