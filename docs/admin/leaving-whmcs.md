# Leaving WHMCS

Your servers are here, and WHMCS still writes the bills. (Are they not? Then begin with [the guide for the whole way](moving-your-business.md).) Before you leave it, you want to know what becomes of each client, and above all of the money. Then you want it to happen on one day. The design is in [ADR-0070](../adr/0070-reading-whmcs.md) and [ADR-0071](../adr/0071-leaving-whmcs.md).

If you want to stay with WHMCS, [it can sell what runs here](whmcs.md). Many hosts do that first, and leave it once the last server is moved.

> **This is new, and nobody has tried it with a real WHMCS.** We may not run WHMCS ourselves: its licence forbids that to whoever builds a program like it. What Innkeeper knows about it is from its public manual, and some of it is a guess. So it checks itself on your own data, and tells you how far you can believe it. Please tell us what it says, without names.

It goes in two parts:

- **The try** (1 to 5) says what would become of each client and of the money, as often as you like. It changes nothing, neither here nor in WHMCS. Begin with it weeks before.
- **[The move](#6-the-day-of-the-move)** (6 to 10) takes a day, and most of it is looking. Nobody but you hears of it, until you write to your customers.

If you only want the sums, or if the dump should not leave its server, [a command](#only-the-sums) is enough.

## 1. Make a dump

On the server with WHMCS, or in phpMyAdmin. These are the tables that are needed:

```bash
mysqldump --single-transaction --no-tablespaces whmcs \
  tblaccounts tblbillableitems tblcancelrequests tblclientgroups tblclients tblconfiguration \
  tblcontacts tblcredit tblcurrencies tbldomains tblhosting tblhostingaddons tblinvoiceitems \
  tblinvoices tblpricing tblproducts tbltax tblusers_clients | gzip > whmcs.sql.gz
```

`whmcs` is the name of the database, which is in `configuration.php`. If one of the tables is not there in your version, leave it out. A dump of the whole database works as well, but it has the password of every client, the keys of your payment services and all cards that WHMCS keeps itself. **So take only these tables**, and treat the file like a safe: it has everybody's name and address.

## 2. Upload it

Open **Moves → From WHMCS** in the console, and choose the file. You need the role owner or *Billing*, and your passkey. If your connection breaks, choose the same file again, and it goes on.

Innkeeper reads the dump, which takes seconds, and **deletes it**. What it keeps has no passwords, no cards and no keys: only who your clients are, what they have, and what is open. That goes 90 days after you used it last, or at once with **Delete all of it**.

If you have [several firms](several-firms.md), each has a page of its own: choose the firm at the top first.

## 3. How far can you believe it?

Look at this before you look at anything else. Innkeeper takes the lines of each bill of the last twelve months, works out the taxes and the total, and compares with what WHMCS wrote. If less than 95 of 100 come out to the cent, it does not understand how your WHMCS reckons, and says nothing about the future.

What does not agree has a button **Show them**. That is worth a look, whatever you do with it. A bill that is not the sum of its lines was changed by hand there, or by another program. And **what is not billed by WHMCS any more** is what went under: a domain whose bill somebody cancelled, or a service that was due long ago. That may be right. Or you have been giving something away for a year.

### Ask WHMCS itself

All of that tests the database with itself. If you want to hear it from WHMCS, Innkeeper asks it for each client: what do they owe, and what credit do they have? It takes a key that may do nothing else:

1. In WHMCS, open **Configuration → System Settings → Manage API Credentials**. Under **API Roles**, make a role that is allowed nothing but `GetClientsDetails`.
2. Under **API Credentials**, make a new one with this role. WHMCS shows an identifier and a secret.
3. WHMCS answers only addresses that it knows. Add your Innkeeper server's to them, in the **General Settings** under **Security**. The page in Innkeeper says which one that is.
4. In Innkeeper, open **Ask it…** under *What WHMCS says itself*, and enter the address of WHMCS and the key.

Innkeeper asks for three clients at a time, so a few thousand take some minutes. You can close the page meanwhile. It keeps the two amounts, and nothing else that WHMCS tells of a client. The key is sealed, and **deleted as soon as all are asked for**, or when you stop it. Delete it in WHMCS as well.

**Do it soon after the dump.** What was billed or paid between the two differs, and that says nothing about Innkeeper. If your currency is written without cents, Innkeeper can only compare whole units of what is owed.

| It says | What to do |
|---|---|
| *WHMCS says: …* | These are WHMCS's own words. Mostly the key is wrong, its role does not allow `GetClientsDetails`, or this server's address is not among those that may ask |
| *It does not answer as WHMCS does* | Write the address at which your clients open WHMCS, without what comes after its folder. If a firewall or Cloudflare stands before it, that may answer instead: let this server through |
| *This is a machine in a private network* | If that is so, tick **It may be a machine in a private network** |
| *It does not answer: …* | WHMCS is away, or its certificate is not valid. Innkeeper asked four times |

## 4. The money

For each currency:

- **Owed now** is what is open of the bills in the state *Unpaid*. In WHMCS, a client's page shows it as *Unpaid/Due*. Compare some of them by eye.
- **A year with WHMCS** is what it will bill in the twelve months after the dump, if everybody pays on time, with taxes. Its *Income Forecast* is near that, but leaves out addons and billable items.
- **A year with Innkeeper** is what we would bill, for the same things, at the prices that your clients have there.

Where the two differ, the reasons are listed, with what each makes, and a button for the clients:

| | |
|---|---|
| **Another tax** | WHMCS takes another tax than Innkeeper would, or none. One of the two is right. Often a product is not marked as taxed there. Or WHMCS does not know a rule that holds for a customer abroad: [Taxes](taxes.md) |
| **The end of a month** | Whoever began on 31 January renews on 3 March there, and on 28 February here |
| **Billed each year** | A domain that WHMCS bills for two or three years at a time is billed each year here, for its part of the price. A registrar renews it for one year |
| **Rounding** | WHMCS may round the tax of each line, and Innkeeper rounds that of the whole bill |
| **Left out** | What stays behind, or has a cycle that Innkeeper does not have, such as every two weeks |
| **Billed again** | What WHMCS does not bill any more, and you have said from when on Innkeeper does |
| **Tax in the USA** | Only [your payment service](taxes.md) knows it. It comes on top when the bill is written |

## 5. Decide what is open

**What has to be decided** gets shorter with each answer. Your answers are kept when you upload a newer dump, so you can begin weeks before you leave.

- **What you sell there**: each product becomes a new one here with one of your [plans](plans.md), one that you sell already, or nothing. Innkeeper proposes the plan with the name of cPanel's package, or the one that it was made into when you [moved the server](moving-a-server.md). You decide once for each product, and everybody keeps their own price.
- **Clients** are new customers here, unless they are here already. Innkeeper knows them by the [module for WHMCS](whmcs.md), or by the email address of their owner, if that person has shown here that it is theirs. If somebody has only typed it, the page says so, and makes a new customer of the client. You can say otherwise for each. Whoever has nothing, owes nothing and has no credit stays behind, unless you want all.
- **A service goes with its project.** Innkeeper finds that by the module, or by its user name and domain. If there is none, its server has not been moved yet, or it is a service that never had one: then say so. If two services in WHMCS name the same project, you say whose it is: whoever orders there can write any domain down.
- **A domain** has to be in an account at a registrar that you have [connected here](selling-domains.md), and its ending needs a price. Otherwise it stays where it is. If somebody has paid for longer than it is registered, renew it at the registrar first: WHMCS has taken the money, and nobody has bought the year.
- **An address without a street, city or country** gets no bill here. Complete it in WHMCS.
- **What WHMCS does not bill any more** needs a day from which it is billed here, or costs nothing.
- **Orders that nobody has accepted** are accepted or refused in WHMCS.

**Save the list of clients** gives you all of it as a table for a spreadsheet, with both sums for each client.

## 6. The day of the move

Take a morning on which you have time, and nothing is due at a registrar. Before it:

- **All servers are [here](moving-a-server.md).** A client whose site is still on the old server stays with WHMCS until it is.
- **Everything is decided** (5), or you know what you leave for later. Those of whom something is open stay.
- **Your account at Stripe is [connected](cards.md)**, if clients pay with cards. It has to be the same account as in WHMCS.
- **There is an email relay**, or no letter goes out later.

Then open **Moves → From WHMCS** and choose **The move**. The page leads through what comes first:

1. **Stop WHMCS.** Take the line with `cron.php` out of the crontab on its server, and write down what it was. From then on, WHMCS writes no bills, charges no card, renews no domain and suspends nobody. Then turn on its **Maintenance Mode**, under *Configuration → System Settings → General Settings*, so that nobody orders or pays there any more. Innkeeper cannot see either of them, so you say that both are done.
2. **Read the last database.** Make the dump again, with the same command as in (1), and upload it. Innkeeper takes only one that came after WHMCS was stopped, and that is from that day. So nobody pays there and is missing here.

**From then on, every day counts.** Nobody writes bills, and nobody renews a domain, until its client is here. The page names the domains that end within 30 days. Bring these clients first.

## 7. Who comes

**First one**, whom you know. Innkeeper brings all that they have in one step, or nothing of it: their address, their contracts with the price and the day that they have in WHMCS, their project, what they owe and what credit they have. If their domain is in your account at a registrar, it comes as well. In that same step, Innkeeper adds up what they will be billed in a year, and compares it with WHMCS. If that is not what the try has said, they do not come, and the list says why.

Look at everything on their page under **Customers**. Then bring ten, and then all. It goes on in the background: you can close the page, and stop it at any time.

What is there afterwards:

| | |
|---|---|
| **A contract** | It is paid until the day before it is due in WHMCS, and began when it began there. They keep their price, whatever your price list says |
| **An open bill** | *Open from bill 2026-0815*, with what is still to be paid. It is no new bill: the taxes on it are WHMCS's, and it is in none of our sums for the tax office |
| **Credit** | It pays what is open first, and the rest their next bill |
| **What is suspended** for a bill | It stays so, and goes on once that bill is paid here |
| **Bills from before** | All of them are on the customer's page and in their panel, to read. The papers themselves stay in WHMCS |
| **A domain that did not come** | The registrar did not answer, or does not know it yet. Innkeeper tries again each hour, and the page says so |

**Nobody is charged and nobody is reminded for what was due before.** Letters about late bills count anew from this day.

### If somebody has to go back

**Take back…** undoes the step: WHMCS has them again. That works as long as nothing has happened here: no bill, no payment, no ticket, no renewed domain, and nobody who has used their invitation. After that, the page says what stands in the way. As soon as nobody is here any more, you can turn the job on WHMCS's server on again, and say so on the page.

## 8. Their cards

WHMCS does not have the cards that your clients saved for Stripe, but two names: that of the client, and that of the card. With these, your account at Stripe can go on charging it. So nobody has to enter their card again.

Make a new key in WHMCS as [above](#ask-whmcs-itself), with a role that is allowed nothing but `GetPayMethods`, and enter it under **Their cards**. Innkeeper asks for all who are here, looks for each card in your account at Stripe, and deletes the key. You can do that again later for whoever came since.

From this day on, the card pays what is due from then on, and nothing from before. The page counts what did not come: cards at another service, cards that WHMCS keeps itself, and those that have run out. These clients read in their letter that they have to enter one.

## 9. The first bills

As long as *Bills that come by themselves* are off, Innkeeper writes none. **Bills → Renewals** shows what will be billed next. Compare some with WHMCS, where you still see the days and prices. Then turn it on.

If you sell here already, they are on. Then the first bills of those who come go out as soon as it is their time.

## 10. Write to your customers

Do this last. The letter says that your customer area is a new one, and that sites, emails, prices and days stay as they are. It says which card came along, what is open, and how they get in. For that, it has an invitation that holds for 14 days, unless they have an account here already. It is in English or German, by their language in WHMCS.

You can add some words of your own. **Read one first**, and then send it to one, or to all. About ten go out each minute, so that nobody takes them for spam: for a thousand customers, that is less than two hours.

The list says who has not come yet. After three days, you can write to these once more.

**There are no passwords any more.** Your customers sign in with a [passkey](customers.md), and some will ask. That is the call to expect in this week.

## 11. The old addresses, and the old WHMCS

Your customers have addresses such as `https://billing.example.com/viewinvoice.php?id=90` in their emails and bookmarks, and your website has some. Your panel knows them:

| What they open | Where they get to |
|---|---|
| `/clientarea.php`, and its parts for bills, services and domains | The same in the panel, once they have signed in |
| `/viewinvoice.php?id=90` | That bill, if it is theirs |
| `/cart.php?a=add&pid=3` | What the product became here, if it is on sale in your [shop](shop.md), and otherwise the shop |
| `/supporttickets.php`, `/knowledgebase.php`, `/announcements.php` | *Help* in the panel, your help pages, your news |

It does not matter whether WHMCS was in a folder, such as `/billing/clientarea.php`. To have the old name lead there:

1. Give WHMCS another name first, such as `old.example.com`, and change its *System URL* as its manual says. Then have only your own addresses let in. **Keep it for as long as you have to keep your books**: the old papers are there, and the tickets.
2. In a project of yours, make a static site with the old name, `billing.example.com`, and have the name lead to this server.
3. In [its rules](site-rules.md#where-paths-lead), lead `/*` to `https://panel.example.com/*`, for now and not for good. What came after the `?` goes along.

If you do not want that yet, WHMCS can do a part of it: enter the address of your panel as its *Maintenance Mode Redirect URL*. Then everybody gets to the panel, and nobody to the very bill.

Delete the API credentials in WHMCS that you have made for this, and its webhook at Stripe once nobody is to go back.

## Only the sums

Get [`ik`](cpanel-form.md#run-it), which is one file and needs no installation, and run it where the dump is:

```bash
unshare -n ./ik whmcs sums -csv sums.csv whmcs.sql.gz
```

`unshare -n` cuts it off from the network, so that you do not have to believe us that it sends nothing. It says something like this:

```text
What ik 0.4.0 reads in this WHMCS database, version 9.0.11, of 28 December 2026.

Does the database agree with itself?
  14965 of 14965 bills are the sum of their lines, their taxes and the credit
  13588 of 13588 paid bills were paid, no less and no more
  2000 of 2000 clients have the credit that the log says

The last twelve months, worked out anew:
  11878 of 11878 bills come out as they are, to the cent
  12089 of 12089 times, something renewed on the day on which we would expect it
  1479 of 1479 clients would get their last regular bill again, from what they have today
  Taxes are added to the prices, and are rounded for each line.

EUR, 1306 clients:
  owed now                   32519.55  of 762 bills
  credit                       446.30
  the next 12 months        414111.48
```

It means the same as [on the page](#3-how-far-can-you-believe-it). `sums.csv` has a line for each client. `-all` shows everything that does not agree, and not only the first ten of each.

Then delete the dump, if you made it only for this.

## What happens with your clients' data

The dump is read by a program of its own, deleted at once, and nothing of it is sent to anybody, us included. The threats and what is done about them are in the [threat note](../security/threat-note-old-billing.md).

**You are the one who answers for it**, as for all else on your server. If you have promised your clients where their data stay, or who works with them, look into that first. Delete the try when you do not need it any more.

**If something does not come out**, we would like to know. Under **How it went, without names**, Innkeeper writes a short text with what helps us: your version of WHMCS, how many of how many agree in each test, how taxes are set, what becomes of clients and products and in which words, and later how the move went. It has no names, no sums of money and nothing that anybody wrote. How far two sums differ, it says in percent. Write one after the try, as the sums of a client are in it only until they come, and one more after the move. **Innkeeper sends it nowhere**: read it, and send it to the person who asked you for it, or don't. Please send no names, no bills and no part of the dump.

## What it counts, and what not

- What is *Active* counts, and what is suspended for a bill, as it goes on once that is paid. What is suspended for something else, or whose end somebody has asked for, does not.
- Orders that nobody has accepted do not count.
- A bill that is only there to pay several others at once is left out, or they would count twice.
- Bills in *Collections* or *Payment Pending* are shown apart.
- Each price is that of the service, whatever your price list says today. The discount of a client's group comes off.
- Tickets, help pages, news, quotes and affiliates stay in WHMCS. So do the passwords of your clients.
- Two currencies are never added.
