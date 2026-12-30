# Leaving WHMCS

Your servers are here, and WHMCS still writes the bills. Before you leave it, you want to know what becomes of each client, and above all of the money. The design is in [ADR-0070](../adr/0070-reading-whmcs.md).

If you want to stay with WHMCS, [it can sell what runs here](whmcs.md). Many hosts do that first, and leave it once the last server is moved.

> **This is new, and nobody has tried it with a real WHMCS.** We may not run WHMCS ourselves: its licence forbids that to whoever builds a program like it. What Innkeeper knows about it is from its public manual, and some of it is a guess. So it checks itself on your own data, and tells you how far you can believe it. Please tell us what it says, without names.

Moving over is not built yet. What there is: **the sums**.

## 1. Make a dump

On the server with WHMCS, or in phpMyAdmin. These are the tables that are needed:

```bash
mysqldump --single-transaction --no-tablespaces whmcs \
  tblaccounts tblbillableitems tblcancelrequests tblclientgroups tblclients tblconfiguration \
  tblcontacts tblcredit tblcurrencies tbldomains tblhosting tblhostingaddons tblinvoiceitems \
  tblinvoices tblpricing tblproducts tbltax tblusers_clients | gzip > whmcs.sql.gz
```

`whmcs` is the name of the database, which is in `configuration.php`. If one of the tables is not there in your version, leave it out. A dump of the whole database works as well, but it has the password of every client, the keys of your payment services and all cards that WHMCS keeps itself. **So take only these tables**, and treat the file like a safe: it has everybody's name and address.

## 2. Look at the sums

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

- **Does the database agree with itself?** What does not is listed, with the client and the bill. That is worth a look, whatever you do with it: something was changed by hand there, or by another program.
- **The last twelve months, worked out anew** is how you know that Innkeeper has understood your WHMCS. It takes the lines of each bill, works out the taxes, and compares with what WHMCS wrote. If less than 95 of 100 bills come out to the cent, it says nothing about the future.
- **Owed now** is what is still open of the bills in the state *Unpaid*. In WHMCS, a client's page shows it as *Unpaid/Due*. Open some of them, and compare with `sums.csv`, which has a line for each client.
- **The next 12 months** is what WHMCS will bill if everybody pays on time, with taxes. Its *Income Forecast* is near it, but leaves out addons and billable items.
- **Clients have it, and WHMCS does not bill it** lists what went under: a domain whose bill somebody cancelled, or a service that was due long ago. That may be right. Or you have been giving something away for a year.

`-all` shows everything that does not agree, and not only the first ten of each.

Then delete the dump, if you made it only for this.

## What it counts, and what not

- What is *Active* counts, and what is suspended for a bill, as it goes on once that is paid. What is suspended for something else, or whose end somebody has asked for, does not.
- Orders that nobody has accepted do not count.
- A bill that is only there to pay several others at once is left out, or they would count twice.
- Bills in *Collections* or *Payment Pending* are shown apart.
- Each price is that of the service, whatever your price list says today. The discount of a client's group comes off.
- Two currencies are never added.
