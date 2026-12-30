# Leaving WHMCS

Your servers are here, and WHMCS still writes the bills. Before you leave it, you want to know what becomes of each client, and above all of the money. The design is in [ADR-0070](../adr/0070-reading-whmcs.md).

If you want to stay with WHMCS, [it can sell what runs here](whmcs.md). Many hosts do that first, and leave it once the last server is moved.

> **This is new, and nobody has tried it with a real WHMCS.** We may not run WHMCS ourselves: its licence forbids that to whoever builds a program like it. What Innkeeper knows about it is from its public manual, and some of it is a guess. So it checks itself on your own data, and tells you how far you can believe it. Please tell us what it says, without names.

Moving over is not built yet. What there is: **a try**. It says what would become of each client and of the money, as often as you like, and changes nothing: neither here nor in WHMCS.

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

Open **Sales → From WHMCS** in the console, and choose the file. You need the role owner or *Billing*, and your passkey. If your connection breaks, choose the same file again, and it goes on.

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
- **Clients** are new customers here, unless they are here already. Innkeeper knows them by the [module for WHMCS](whmcs.md), or by the email address of their owner. You can say otherwise for each. Whoever has nothing, owes nothing and has no credit stays behind, unless you want all.
- **A service goes with its project.** Innkeeper finds that by the module, or by its user name and domain. If there is none, its server has not been moved yet, or it is a service that never had one: then say so.
- **A domain** has to be in an account at a registrar that you have [connected here](selling-domains.md), and its ending needs a price. Otherwise it stays where it is. If somebody has paid for longer than it is registered, renew it at the registrar first: WHMCS has taken the money, and nobody has bought the year.
- **An address without a street, city or country** gets no bill here. Complete it in WHMCS.
- **What WHMCS does not bill any more** needs a day from which it is billed here, or costs nothing.
- **Orders that nobody has accepted** are accepted or refused in WHMCS.

**Save the list of clients** gives you all of it as a table for a spreadsheet, with both sums for each client.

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

**If something does not come out**, we would like to know: which test it is, how many of how many, your version of WHMCS, and how taxes are set there. Please send no names, no bills and no part of the dump.

## What it counts, and what not

- What is *Active* counts, and what is suspended for a bill, as it goes on once that is paid. What is suspended for something else, or whose end somebody has asked for, does not.
- Orders that nobody has accepted do not count.
- A bill that is only there to pay several others at once is left out, or they would count twice.
- Bills in *Collections* or *Payment Pending* are shown apart.
- Each price is that of the service, whatever your price list says today. The discount of a client's group comes off.
- Two currencies are never added.
