# 0070. Reading WHMCS

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P4 on 2026-12-28
- **Date**: 2026-12-29

## Context

The twelfth slice of the [P4 plan](../p4-plan.md#12-reading-whmcs-l). All servers of a host are here, and WHMCS still bills. Before they leave it, they want to know what will become of each client, and above all of the money: what is owed, what credit people have, and what comes in over the next year. So this slice has **a try**: Innkeeper reads the database, says what it would do, and changes nothing. The host can do it again as often as they like. The next slice then really moves.

The plan sets the measure: **the sums agree with those of WHMCS, to the cent, for each client and currency.**

The difficulty is that we must not run WHMCS ([why](../p4-plan.md#we-must-not-use-cpanel-or-whmcs-to-build-this)), and have seen no real database. The reports of hosts ([ADR-0059](0059-what-is-in-real-archives.md)) wait for the lawyer. So everything here comes from their public manual and the description of their interface for programs, and some of it is a guess. **A guess about money must not look like knowledge.** Most of this decision is about how to find out where we are wrong, on the host's own data, and to say so.

### What WHMCS's documentation says

| | |
|---|---|
| [What renews when](https://docs.whmcs.com/9-1/billing-and-invoicing/billing-logic/) | Each service, addon and domain has a *next due date*. Some days before it, it is billed. When the bill is paid, the date moves on by one cycle. With *Continuous Invoice Generation*, a second date, the *next invoice date*, moves with each bill. Two bills for the same thing and the same day are never made |
| The cycles | Free, once, a month, a quarter, half a year, a year, two and three years. We have the same ones |
| The end of a month | A month is added as PHP does it. Who began on 29 January renews on 1 March. It does not say what comes then; if a month is added to that, it is the first from then on. With us it is 28 February, and 29 March |
| [One bill or several](https://docs.whmcs.com/9-1/billing-and-invoicing/invoice-configuration/) | What a client has with the same day and the same way to pay is one bill, unless the client or their group has *separate invoices* |
| [Taxes](https://docs.whmcs.com/9-1/payments/tax-configuration/) | On top of a price or in it, for the whole installation. Up to two rates, by country and state, and the second may count the first in. Rounded for each line or for the bill. Whether something is taxed is set for each product, and for domains and other things as a whole. A client can be exempt |
| [Bills](https://docs.whmcs.com/9-1/billing-and-invoicing/credit-and-debit-notes/) | Since 9.0, a bill that has left the draft does not change. What it comes to now is its amount, less credit notes, plus debit notes, less what was paid. Since 9.1, a host can turn that off, and then it is as before. The manual does not say where the notes are kept. [A user found them](https://whmcs.community/topic/356504-critical-financial-report-issues-after-updating-to-whmcs-900/) in tables of their own, and among the payments |
| [Credit](https://docs.whmcs.com/9-1/payments/credit-balances/) | It comes from paying too much, from *Add Funds*, or from the staff. New bills use it by themselves |
| [What a client's page counts](https://docs.whmcs.com/9-1/clients/client-profile/summary-tab/) | *Unpaid/Due* is what is still open of the bills in the state *Unpaid* |
| [What it says of a client](https://developers.whmcs.com/api-reference/getclientsdetails/) to a program | What they owe, and what credit they have, among other things |
| [Income Forecast](https://docs.whmcs.com/9-1/system/reports/) | All active services and domains, with longer cycles spread over the year, and without addons and billable items. So it is near what we work out, and not the same |

The names of tables and columns are not documented, but for some forty tables. The fields of the interface are, with examples. That the columns are called alike is what we assume.

## Decision

### Getting the database

1. **The host makes a dump and uploads it in the browser** (Q1): *Console → Sales → From WHMCS*. The guide has a command that takes only the tables that are needed. Those with cards, passwords of staff, emails and logs are not among them. A dump of all works as well.
2. **Innkeeper reads it once, and deletes it** (Q2). It keeps what the list and the sums need: who the clients are, what they have, what is open. Passwords, hashes, card numbers, keys of payment services and the texts of tickets are never taken over from the file into anything. What is not on a list of tables and columns in the code is skipped while reading.
3. **The dump is hostile**, as each client could write into the database. The reader of ADR-0059 runs none of it. It has limits for the length of a value, the number of rows and the memory that all of it takes. (While building it: another process of the control plane reads it, which has 2 GB of memory, 20 minutes of processor time, no database, and cannot write a file. Whatever a dump does to it, it does not do to the panel.)
4. **The try belongs to one firm** of the host ([ADR-0069](0069-several-sellers.md)). One that has WHMCS twice makes two.

### Knowing what we read

5. **A version that is not known is not read as if it were.** If a table or a column is missing that the sums need, the try says which, and shows no sum that would need it. Words that we do not know, such as another status of a bill, are counted and shown with what they concern. Nothing is taken for the most likely case.
6. **The database with itself.** Each bill has to be the sum of its lines and its taxes; what is still open, its total less what was paid and credited; a client's credit, the sum of its log. Whatever does not add up is listed, with its bill or client.
7. **Last year anew.** This is the test that we can do without WHMCS. Innkeeper takes the lines of each bill of the last twelve months, works out the taxes and the total by the rules as we understand them, and compares with what WHMCS wrote. It does the same with the days on which things renewed. **Only if we can tell what was, do we say what will be.** The page shows how many bills agree to the cent, and lists the others.
8. **WHMCS's own word** (Q4). If the host makes a key for its interface that may do nothing but read clients, Innkeeper asks it for each client: what do they owe, and what credit do they have? Then the two sums stand side by side. The key is sealed, and gone with the try. (While building it: it is gone as soon as every client was asked for, or somebody stops it, or WHMCS says no. A newer dump needs it anew. The first client is asked for alone, so that a wrong key is tried once. An answer is read for four things: whether it is about that client, what they owe, their credit, and an error. WHMCS writes what is owed for people, such as *$2,645.80 USD*, in one of four forms, one without cents.)

### The sums

9. **For each client: what they owe, what credit they have, and what will be billed in the twelve months from the day of the dump**, if everybody pays on time. All of it in the client's currency. Two currencies are never added.
10. **The next twelve months are worked out twice**: by WHMCS's rules, and by ours, with the prices that the services have there. Innkeeper's side uses the code that writes our bills, and no copy of it.
11. **They differ in some places, and each is named**, with the clients whom it concerns: a tax that we would take and WHMCS does not, or the other way round; a cent, as WHMCS rounds each line; a bill more or less within the year, because of the end of a month; something that has no counterpart here. The page says how much each reason makes. (While building it: there is one more, for what WHMCS does not bill any more and Innkeeper would. The reasons of each client add up to the difference, to the cent: first what is left behind, then what is billed again, then the days, and what remains is the tax, or how it is rounded.)
12. **The price stays what it is.** What a service costs there becomes what was agreed with this customer here (ADR-0045, decision 14), whatever the list says today. That holds for discounts of a group as well.

### What becomes of each

13. The words are those of the moves ([ADR-0060](0060-an-account-becomes-a-project.md), decision 2): *comes along*, *comes changed*, *stays behind*, *has to be decided*.

   | There | Here |
   |---|---|
   | A client | A customer: the one whom the module made for them ([ADR-0065](0065-behind-whmcs.md)), or whose owner has that email address, or a new one |
   | Their users and contacts | People of the customer. Contacts get no way in, but bills go to those who get them today |
   | A client without anything: no service, no domain, nothing open, no credit | Stays behind, unless the host wants all (Q5) |
   | A product | One of ours, or a new one (14) |
   | A service | A contract, with its own price and its next day, and the project that belongs to it (15) |
   | An addon | A contract of its own, beside that of its service |
   | What they have, and WHMCS does not bill any more | Has to be decided: from when on it is billed here, or that it costs nothing |
   | A domain | A domain, if it is in an account at a registrar that is connected here. Otherwise it has to be decided |
   | An open bill, and credit | An opening entry in the ledger ([D3](../p4-plan.md#decisions)) |
   | Bills that are paid, tickets, help pages, news | To read, and to look through, with the next slice. The try counts them |
   | Billable items that come again | A contract, if their cycle is one of ours. Otherwise it has to be decided |
   | Orders that nobody has accepted | Have to be accepted or refused in WHMCS first |
   | Quotes, affiliates, promotions that nobody has any more, to-do lists, logs | Stay behind |

14. **Products are decided once for each**, and not for each service. Innkeeper proposes: the product here with the same name; otherwise a new one, with the plan that the module names, or the plan that was made of cPanel's package ([ADR-0063](0063-from-a-running-server.md), decision 8). What runs nowhere becomes *something else*. A product can also stay behind, and the page then says which clients would lose what.
15. **Services find their projects** by the number that the module has for them, and otherwise by user name and domain among the projects that came from the old servers. Where two could be meant, somebody decides. A service without a project is said: either its server has not been moved yet, or it is a service that never had one.
16. **The answers are kept for the next try.** Somebody who has decided forty products does not do it again tomorrow. If something new came since, only that is asked.
17. **What has to be decided is a list that gets shorter**, and the page says when nothing is left. That is the sign that the next slice may begin.

### Who may

18. Owners and *Billing* (`sales.manage`), with a passkey used just before for uploading, for the key, and for taking the list along as a file. All of it is in the audit log, without what was in the dump. No program can do any of it.
19. What was read goes when somebody deletes the try, and by itself 90 days after the last one.

## Questions for the owner (decided as recommended, 2026-12-29)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **How does the database get here?** | (a) As a file, uploaded in the browser. (b) Innkeeper fetches it each night by SSH from WHMCS's server. (c) Only by WHMCS's interface. | **(a)**. It works wherever WHMCS runs, also on somebody else's server. With (b), Innkeeper could read everything on a machine of which it needs twenty tables. With (c), taxes and billable items are missing, and thousands of clients take thousands of calls. |
| Q2 | **What do we keep of it?** | (a) What the list needs, and the file goes at once. (b) The file, until the move is done. | **(a)**. It is the most valuable file that a host has. |
| Q3 | **What if the sums differ?** | (a) The reason is named, and the host decides. (b) We bend ours until they agree, with another price. | **(a)**. Most differences are taxes, and there one of the two is right. A price that hides this would write it into each bill from then on. |
| Q4 | **Do we ask WHMCS itself?** | (a) Yes, if the host gives a key, and only for the two sums of each client. (b) No. | **(a)**. It is the only number that is not ours. The host can also open the page of some clients and compare by eye. |
| Q5 | **Which clients come?** | (a) Those who have something, owe something, or have credit. (b) All. | **(a)**, and the host can choose (b). After ten years, more than half of the clients are often gone, and the law on personal data asks why one would take them along. |

## How

- **`internal/migrate/whmcs`** gets a `Book`: what was read, with types, and the sums by WHMCS's rules. It needs no database and no network, so `ik whmcs sums FILE` prints the same on any machine.
- **`internal/oldbilling`** is the control plane's side, contract `innkeeper.oldbilling.v1`. WHMCS is the first program that it reads, and the only one for now.
- **Amounts** are whole numbers with four decimals while they are WHMCS's, and `internal/money` once they are ours. No fraction is dropped in silence: an amount with more decimals than its currency has is listed.
- **The made-up WHMCS** (`whmcstest`) gets the forms of 8.13, 9.0 and 9.1, two tax rates, taxes within the price, two currencies, groups, addons, bills that were paid in part, credit notes, and clients who mean harm. It bills by itself, day by day, with code of its own that shares nothing with the reader. So the sums that the reader works out can be compared with what then really happens in that made-up year.

## Pull requests

1. This decision.
2. **The book, and the sums by WHMCS's rules**: reading, the database with itself, last year anew, the next twelve months, `ik whmcs sums`.
3. **The try**: upload, the list, the answers, our sums beside theirs.
4. **Its page** in the console.
5. **WHMCS's own word**.
6. The guide, the threat note, the server checks on both systems.

## Not in this slice

- **Anything that changes something here.** That is slice 13, with the open bills, the cards and the day itself.
- **Resellers with a WHMCS of their own.** The try belongs to a firm, so it could be theirs. But then strangers upload files of some gigabytes, and we would rather see hosts do it first.
- **Other programs** than WHMCS.

## Consequences

- A host sees on the first evening whether Innkeeper has understood their WHMCS, and we hear of what it has not.
- We say in public how WHMCS reckons, as far as its manual tells. Where a real database shows something else, *last year anew* does not agree, and the rule is mended.
- As long as no host has tried it on a real database, `docs/alpha.md` says so.
- The year is worked out twice, by two sets of rules, so there are two places to get wrong. That is the point: they were written from different sources.

## Alternatives considered

- **Doing the move and taking it back**, in one transaction of the database that ends with a rollback. It would use all real code. But it would hold the locks of thousands of customers and of the audit log for minutes, on a server where others work.
- **Comparing with WHMCS's exports as files.** The manual does not say which columns they have. The interface is described field by field.
- **Reading the database directly**, over the network. Hosts would have to open MySQL to another server.
