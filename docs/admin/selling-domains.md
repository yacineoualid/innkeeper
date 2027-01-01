# Selling domains

Your customers can have a domain with their hosting, without going to somebody else for it. You sell it as a reseller of a **registrar**: that is who may register domains with the registries ([ADR-0053](../adr/0053-domains.md)). It is for a [commercial hosting service](products-and-prices.md).

> **Not tried with a real registrar yet.** All of this works with made-up ones, which we wrote from the documentation of Openprovider and OpenSRS. So **do not sell domains to real customers yet**. If you have an account for trying out at one of the two, [tell us](https://github.com/yacineoualid/innkeeper/issues) what you see with it.

What you do with domains that you or your customers have already is in [Domains and DNS](domains.md).

## Your account with a registrar

You need an account of your own, with money in it: each domain is paid from that at the moment in which it is registered or renewed. Innkeeper knows two registrars. You can have both.

| | [Openprovider](https://www.openprovider.com/) | [OpenSRS](https://opensrs.com/) |
|---|---|---|
| Good for | Many endings of European countries, `.de` too | North America |
| What you enter here | The name and password of a contact person that you make for Innkeeper alone | Your name as a reseller, and a key |
| What to turn on there | The access under **API**, on the page of that contact person | The address of your server, among those that may call. OpenSRS takes calls from no others |
| For trying out | A place of its own at `cp.sandbox.openprovider.nl`, with another account | A place of its own, *Horizon*, with another key |

**Products and plans → Domains** connects it. Innkeeper signs in at once, and shows whose account it is and how much money is there. If the registrar does not let it in, the page says what to do. The password or key is kept encrypted, and nobody can read it here again.

**Try it out first**, with an account for that: tick **It is an account for trying out**. Nothing that is registered with it is in the world, and it costs nothing.

Each hour, Innkeeper signs in again and looks how much money is there. If the registrar does not let it in any more, such as after somebody changed the password there, those who do the billing get an email. They get one, too, if the money does not reach for the domains that have to be renewed within 30 days. The page shows how many those are, and what they cost.

**Disconnect** has Innkeeper forget the password or key. Domains that are registered there stay registered. If you connect the same account again later, they go on where they were.

Owners and staff with the role *Billing* can do all of this, and it is in the [audit log](staff-and-roles.md).

## Endings and their prices

An **ending** is what comes after the name, such as `.com`. Under **Products and plans → Domains**, add those that your customers will want. Innkeeper asks your registrar about each. If you have an account with both, it takes the one that charges less, and you can change that.

**Not every ending can be sold.** Innkeeper sells those for which it knows all that has to be asked:

- those of three letters and more, such as `.com`, `.shop` or `.berlin`, except the ones for members of a trade, such as `.bank`;
- of the countries, for now `.at`, `.be`, `.ch`, `.co`, `.de`, `.eu`, `.io`, `.me`, `.nl` and `.us`.

`.uk` comes after 11 May 2027, when its rules change to those of `.com`. For each ending that it does not add, the page says why.

### Your prices

**Each year costs the same**, the first one too, and so does moving a domain here. If you want the first year to be cheaper, make a [voucher](products-and-prices.md#vouchers) for the ending. Then the shop says what it costs later in the same sentence. A voucher for all that you sell takes something off the hosting in an order with both, and not off the domain.

**To get a domain back** is a price of its own. If a domain [ran out](#when-a-domain-runs-out), its owner can still have it back for some weeks. In the first days, that costs a year with many registries. Later, registrars charge a lot for it, often 50 euros and more, and that is what this price is for. It comes on top of the year. If you leave it empty, nobody can have a domain back then.

**Have prices proposed**: say how much comes on top of what your registrar charges, in percent and as a fixed sum, and how it is rounded. Innkeeper fills in all prices by that. Look through them, change what you like, and **save**. Nothing changes before that.

Under each ending stands what is left for you of a year: your price without the tax, less what the registrar takes. It is worked out for somebody in your own country who buys for themselves. If the registrar charges in another currency, Innkeeper takes the rate of the European Central Bank.

**On sale** has customers find the ending. They see them in the order of your list, so put the ones first that you want to be seen.

**You sell in other currencies, too?** Choose the currency above the list, and enter the prices for that one. Nothing is converted for your customers.

**Whoever has a domain keeps the price** at which they took it, until you raise or lower it for them: under **More**, **Earlier prices**, as with [other products](renewals.md#another-price-for-those-who-have-it).

### What the registrar charges

Innkeeper asks each day. If an ending on sale costs you more than what is left of your price, those who do the billing get an email, once.

**More**, next to an ending, has all that the registrar charges, and for how long a domain can be had back:

| | |
|---|---|
| **The first year**, **each other year**, **moving one here** | What it takes from your account at that moment |
| **Getting one back** | What it takes once a domain ran out. The next year comes on top. In the first days, many take no more than that year |

OpenSRS does not say what it charges for getting a domain back, nor for how long that is possible. Look it up there before you set a price.

## In the shop, together with hosting

As soon as the [shop](shop.md) is open, an ending is on sale and you have [name servers of your own](domains.md), the shop has domains, too:

- **A page of its own**, `/store/domains`: a field to find a name, and below it all your prices, with the name of your registrar, its contract with holders, and the rights of holders as [ICANN](https://www.icann.org/resources/pages/benefits-2013-09-16-en) puts them. The list of your products links to it.
- **Names for whoever has none yet**, if you turn that on under **Settings → What it does for your customers**. A visitor says in a few words what their site is about, and a [language model](assistant.md) thinks of names. They see only those that your registrar says are free. It costs you a little each time, and has limits: a few an hour for each visitor, about 200 a day for all, and its part of your budget. Nobody checks whether a name is somebody's brand, and the page says so.
- **A part of the order page**, for each product with a site: *Register a new one*, *Use one that I have*, or *Decide that later*. The domain is in the same order, with one payment and one bill.

**Whoever orders is the holder**, with the address of the bill. The page asks only for what is missing, such as a telephone number. If the domain is for somebody else, they tick that, and enter who it is.

**It is registered once the order is [accepted](shop.md#what-an-order-becomes)** and there is a project for it. Whoever pays by transfer has it after the money is here, and until then somebody else can take the name. The page says so.

**The site is there first**, at [its address below your domain](setup-and-settings.md#addresses-for-new-sites), some seconds after the payment. The domain comes a minute or two later. As soon as a visitor would see the site there, with a certificate, **a new WordPress moves to it by itself**. If that does not work within a day, it stays where it is, and the panel [offers the same](wordpress.md).

**If somebody else was faster**, the money for the domain goes back, and the hosting stays.

**Hosting for which you make the project yourself**, such as one that no server has room for: the domain waits, and then leads to your project. If there is none, it is not registered, and the money for it goes back.

**A link with a name in it**: `https://panel.example.com/store/order/PRODUCT#domain=tulips.com`. The part behind the `#` stays in the browser, so no log has it.

Strangers cannot order a domain without hosting. An order with a name that false pages like to use [waits for you](shop.md#orders-that-wait-for-you).

## How a customer orders one

As long as the shop is open, customers find **A domain** in their panel, under **What you have**, at *Something more*.

1. **They look for a name.** The page says which names are free, with each ending on sale, and what a year costs. Names have letters from a to z, digits, and hyphens between them. Others are written in another way, such as *ue* for *ü*, and the page says so. A name that costs more than others of its ending is not sold.
2. **They say where it leads**: to a project of theirs and one of its sites, or to name servers with somebody else. The first needs [name servers of your own](domains.md). Without them, **Products and plans → Domains** says so, and your customers can only choose the second.
3. **They say whose it is.** Registries want the name, the address, an email address and a telephone number. What is known is filled in already.
4. **They agree to the registrar's contract with holders**, order, and get a bill like any other. Whoever keeps a card or another way to pay has it paid by itself.

Nobody writes down for which names somebody looked. Each network can look for about 30 names in a row, and then for one every five seconds. A customer whose last three domains are not paid yet cannot order another one, as each costs you money at once.

**What the holder agrees to** is written by the registrar, and for endings of countries by the registry, too. Both registrars want each holder to agree. Innkeeper shows the links next to the tick, and keeps the words with the order. Have a lawyer look over them once, as over the rest of the order page.

### What happens then

Usually, all of this takes a minute or two:

1. Innkeeper makes the domain's DNS here and signs it, if it leads to a project.
2. It has the registrar register the domain. The money for it leaves your account there.
3. It gives the domain to the site, has the registry write down the key of the DNS, and locks the domain, so that nobody can move it away.

The customer sees each step on the page of their order, and gets an email at the end. Some registrars write to the holder, who then has to confirm their email address. If they do not, the domain stops working after 15 days. The email says so, and so does your list.

**If somebody else was faster**, the contract is taken back whole, and the money goes back by itself. If it was a transfer, the page **Bills → Renewals** says what you have to send back.

**If somebody had entered the name here before**, without having it, their entry goes once the domain is registered, and they get an email. If they have mail for it here, or if it is in a project of your own, it cannot be ordered: look at it first.

### Moving a domain here

Customers who have a domain with another provider can have it move to you. In their panel, they look for its name, and **Move it here** stands next to it. It costs what a year costs. Strangers order hosting first, for the domain that they have, and move it later.

They get a **code** from the present provider, and have the domain unlocked there. Then they say where it is to lead:

- **To a project here.** Innkeeper reads the records that the domain has, shows them, and makes its DNS with them before it moves. It looks at the names that most domains have. Whoever has others adds them to the project right after the order. Until the domain is here, visitors get to where the site was, and mail goes where it went. If they choose a site here, it takes over once the domain has arrived.
- **Where it leads now.** Its site and its mail go on as they are, and only you look after the domain from now on. It has to be so if its DNS is signed by its present provider (DNSSEC). To have it lead here, they have that turned off there, wait a day, and order then.

**It takes minutes or days**, as its registry has it. The page of the order says so, and the customer gets an email once the domain is here. With endings of three letters and more, such as `.com`, a year is added to what is left. With endings of countries, the registry decides. Innkeeper asks the registrar until when the domain is registered, and sends no bill for the time before that.

**If it does not go on**, that is mostly the customer's to mend, so they get the email, and not you:

| What it says | What they do |
|---|---|
| The code is not right | Get a new one, and enter it on the page of the domain. Some codes hold for some days only |
| It is locked, or too young to move | Have the lock taken off. With many endings, 60 days have to pass after a domain was registered, was moved, or got another holder |
| Its present provider did not let it go | Ask there, and try again |

They can try for 30 days, or leave the domain where it is. Then the order ends, and the money goes back. In your list, such a domain **waits for the customer**, with the reason. Too little money in your account at the registrar is yours to mend, as always.

**If a consumer withdraws**, the domain does not go back to its registry, as it was theirs before. It stays registered to its end, is not renewed, and they can move it on. What you paid your registrar for the year is lost. Ask a lawyer whether that has to be so.

### Domains that wait for you

**Products and plans → Domains** lists the domains of your customers. Those on their way come first. **Needs you** stands next to one that does not go on without you, and the line below says why. Those who do the billing get an email, too. The usual reasons:

| What it says | What to do |
|---|---|
| There is not enough money in your account | Put some in, at the registrar |
| The registrar does not let Innkeeper in | Enter the new password or key above |
| The registry did not register it, or refused it | Read why. Often, something about the holder is not as the registry wants it |

Innkeeper tries again by itself, every ten minutes to every hour. **Go on now** has it try at once.

**Give up** ends the order. The money goes back, and the customer gets an email. Innkeeper asks the registrar first: a domain that is there already cannot be given up.

**After a [backup](backups.md) was put back**, no domain is registered before you have said that the books are right, as with bills. Then Innkeeper looks at the registrar first, so nothing is registered twice.

## Domains that you have already

**In your account, and not in Innkeeper** is a list on the same page. It has each domain at your registrar that no customer has here: those from before Innkeeper, and those that were registered after the last [backup](backups.md) that you put back. Innkeeper looks for them as soon as you have connected the account, then once a day, and at once with **Look now**.

**Give to a customer…** makes one of them a customer's:

- **Customer**: if the name is in a project of one of your customers already, they are chosen for you.
- **Price**: what a year of the ending costs. If you agreed on another amount with them, enter it. An ending needs a price for that, and need not be on sale.
- **It counts as paid until the day on which it ends.** The first bill is for the year after that, and comes 30 days before. Write bills for the time before in the program that you used until now, or by hand.

From then on, the domain is like all others: the customer has it under **Domains**, it renews once it is paid, and Innkeeper locks it if its registry has a lock. It leads where it led. If its name servers are yours, and a project of the customer has its DNS, it belongs to that project. Where the registrar says whose it is, Innkeeper takes that over.

If the name is in a project of somebody else, or in one of your own, Innkeeper says so and gives it to nobody. Settle that first.

**It is our own** puts a domain aside that you use yourself. Nothing happens to it: Innkeeper does not renew it, so leave its renewing on at your registrar.

## Each year

**What is paid is renewed.** The registrar's own renewing is off, so you pay for no domain that somebody has ended. Each hour, Innkeeper compares until when each domain is paid with the day by which the registrar has to know that it goes on. That day is often the last one of the year. Some registries want to know days or weeks earlier, and Innkeeper goes by what the registrar says.

| Days before that day | What happens |
|---|---|
| 45 | The customer hears that it renews, until when, and what it costs. That is as with [everything that renews](renewals.md), and as many days as you choose there |
| 30 | The bill for the next year comes. With a card or a debit, it is paid by itself |
| | As soon as it is paid, the domain is renewed. Openprovider does that for some endings only in the last four weeks. Then Innkeeper asks again each day |
| 10 | The last day to pay. Those who do the billing get an email with the domains that are not renewed yet, and why |
| 2 | A domain that nobody has paid is renewed all the same, if that customer owes you nothing else for which the time is over |

**The last line is your choice**, below the list in **Products and plans → Domains**. It risks the price of one year at the registrar. Without it, a transfer that somebody forgot takes their site and all their mail down. The bill stays open, and becomes a [late one](late-bills.md) like others.

If somebody owes you more, you decide: **Renew it now…** next to the domain has it renewed at once, whoever pays. Nobody can take that back at the registrar, so it is offered in the last two months alone.

**A domain whose contract ends is not renewed.** It stays registered until its day, and then [runs out](#when-a-domain-runs-out).

**Nothing is renewed twice**, also if an answer of the registrar is lost: Innkeeper writes down from which day it asked for another year, and looks how long the domain lasts before it asks again.

### What Innkeeper notices at the registrar

Once a day, it compares all its domains with the registrar's list. If something is not as it was, you get an email, and the domain has a note:

| What it says | What to do |
|---|---|
| Somebody renewed it at your registrar | It lasts longer than your customer has paid. If that is all right, press **I have seen it** |
| It ends earlier than before | Ask your registrar |
| Your registrar renews it by itself, whoever pays | Turn that off there, or you pay for domains that nobody wants |

A lock that somebody took off there is put back on, unless the customer wanted it off.

## When a domain runs out

It does if its contract ends, or if nobody paid for the next year and you do not renew it all the same.

**Its owners hear of it from you**, whatever the registrar writes:

| | |
|---|---|
| About a month before | If its contract ends: from when on it does not work, how the contract goes on, and how the domain moves elsewhere |
| About a week before | The same again. Now also if its bill is not paid, with a link to that |
| Within a day after | That it ran out, and how to have it back: until when that costs what a year costs, and until when it is possible at all, as far as the registrar says |

The site and the mail stop working there on that day: the registrar leads the domain to a page of its own. Its DNS here stays as it is.

**Having it back** is on the domain's page in the panel:

- **If the bill for the next year is open**, they pay it, and the domain comes back within the hour. That goes as long as it costs you no more than a year.
- **If the contract has ended**, they press **Have it back…**, see what it costs, and order it. In the first days, that is the price of a year. Later, your price for getting one back comes on top. It works although the ending is not on sale any more.

It comes back as soon as it is paid. Innkeeper gives it the name servers that it had, and the key of its DNS. It works again some minutes later, and everywhere within two days.

**The year at the registry began when the domain ran out**, whenever somebody pays for it. So the first bill is for the days up to the next end, at the price of a whole year. The order page says which day that is.

**What if they do not pay?** Once getting the domain back costs more than a year, its contract ends by itself, and the bill for that year is taken back: nobody owes anything for a year in which the domain was not theirs. They get an email, and can still order it back for the higher price.

### If somebody paid, and it ran out all the same

That can only happen if the registrar did not do what it should for days, or if there was no money in your account. As long as it costs you a year, Innkeeper gets the domain back by itself. Once it costs you more, that is your decision. The domain has **Needs you** next to it:

- **Have it back now…** has the registrar do it, and you pay what that costs.
- **End its contract…** takes the bill back. What the customer paid is theirs again. They get an email.

The same two are there for each domain that ran out, as long as somebody has a contract for it.

**In your list**, those that ran out stand by themselves, with what getting one back costs you now and until when it is possible. OpenSRS does not say for how long that is. It shows a domain for as long as that costs a year, and Innkeeper gives up 90 days after its end.

**When nobody has it back in time**, the registry gives the domain to whoever comes first. The owners get an email, and their contract ends if it had not. If they had ordered it back, all of their money goes back.

If one of you gets a domain back at the registrar's own page, Innkeeper notices within six hours, and goes on as if it had done that itself.

## Ending a domain, and withdrawing from one

A domain is a contract of its own, also if it was ordered with hosting. Each goes on without the other.

**Whoever ends it** has it until the day until which it is paid. The page and the confirmation say until when it stays registered, that anybody can register it later, and that moving it to another provider before that is how one keeps it. Then it [runs out](#when-a-domain-runs-out). A consumer who ends it with a month's notice in a later year gets the rest of the year back, and the domain stays registered to its day all the same.

**Consumers who [withdraw](shop.md#withdrawing) within 14 days** pay for the days until then, if they asked you to begin at once. What comes back is yours to bear: your registrar gives back nothing, as a rule.

- **A day later, the domain goes back to its registry.** Until then, they can get the code on its page and take it along. Whoever has the code keeps the domain registered until it has moved.
- **If the registry does not take it back**, it stays registered to its day, and nobody renews it. They get an email that says so. Some take domains back in the first days only.
- **If it is not registered yet**, nobody registers it any more, and all of the money goes back.
- **If they had [moved it here](#moving-a-domain-here)**, it was theirs before, and stays registered to its end.
- **If they had it back** after it ran out, your price for that stays with you, once it is done. The order page has them agree to that.

**On the page without a sign-in**, whoever enters the number of an order withdraws from all of it, the hosting and the domain. A name such as *tulips.com* can be both the domain and a site in the hosting. If it is not clear which one somebody means, Innkeeper ends neither, and [asks you](shop.md#withdrawing). That holds for [cancelling](renewals.md) there, too.

**If a card was stolen**, and you [give the money back](cards.md#if-a-bank-warns-you), the domains that it paid go back to the registry at once. Nobody gets their codes any more.

## What your customers do with their domains

It stands under **Domains** in their project, with all their others, and says until when it is theirs and what a year costs. [Its page](domains.md#the-page) has all about it: where it leads, whose it is, its records and its mail. One that leads to none of their projects stands in each of them. **All that you registered** lists every one, also those of other projects, and changes several at once. Without a project, *Registered domains* is in the menu.

Only a customer's owners see until when a domain is registered and can change something about that: under **Whose it is…**, **Where it leads…** and **Move it away…**. For what could take a domain from somebody, they need a passkey that was used in the last ten minutes, and **all owners get an email** that says who did what, and when.

You reach the same page from your own list, with **Holder and more**. What you change there stands in the [audit log](staff-and-roles.md) with your name, and the customer gets the same emails.

| | |
|---|---|
| **Where it leads** | To one of their projects, or to name servers elsewhere. For a project, its DNS is made there first. If its DNS is signed and is to be elsewhere, that takes about two days: everybody has to forget the signature first, or nobody finds the domain. Until then, all stays as it is, and they can change their mind. If the registry does not take the new name servers, the domain stays where it was, and they read why |
| **Whose it is** | The holder, with address, email and telephone number. The new one agrees to the registrar's contract like the first one. If the email address is another one, the registrar writes there and wants an answer. Some registries make an order of its own of it, which can cost money: there, Innkeeper says that they have to ask you |
| **The holder's address** | Until it is confirmed, the page says so, with the last day, and can have the registrar's email sent again |
| **Its lock** | It is locked to begin with, so nobody can move it away. Registries of countries often have no lock |
| **The code to move it away** | One click takes the lock off and shows the code. Innkeeper keeps it nowhere |

**When a domain moves away**, nobody is asked why, and it costs nothing. In the first 60 days, the registrar can refuse, and the page says until when. Innkeeper looks each hour whether the domain has left. Then its contract ends, a bill for the next year is taken back, and its owners get an email. The rest of the year that they paid moves along with it. Its DNS stays here until they remove it.

**A domain that is gone from your account**, although nobody had its code, has *Needs you* next to it. Ask your registrar.

**If the registry does not like the holder**, before a domain is registered, your customer can put that right on the same page. It goes on by itself.

**DNSSEC follows by itself**: if somebody turns the signatures of the DNS off, or removes the DNS, Innkeeper takes the key from the registry. If they turn it on again, it brings the new one.

### Several at once

Whoever has two domains or more finds **Change several at once…** below the list. They tick the domains, and then

- have them lead to other name servers, or to a project here,
- lock or unlock them,
- say that they are not renewed, or that they are after all.

It goes from domain to domain, as each has to be asked for at the registrar. The page says for which ones it worked, and why it did not for the others. Those stay ticked, so that they can try again.

## What stays yours to do

- **Answer your registrar.** If somebody complains about a domain of a customer of yours, such as for false pages or spam, the registrar writes to you and expects an answer soon. [Reports](reports.md) that reach you by yourself are in the console.
- **Do not call yourself accredited**, and do not use ICANN's logo. You sell for a registrar who is. The shop names it on the page of prices, with its contract and the rights of holders. ICANN wants to have that there, and also what a late renewal costs and how you warn people.
- **Keep money in the account.** Nothing is registered or renewed without it.
- **Protect the account.** Whoever has it has all of your customers' domains. Turn on the second factor at the registrar, make a contact person or key for Innkeeper alone, and let only the server's address in, where that can be said.
- **Have a lawyer read** what customers agree to when they order a domain, and what comes back when they withdraw.

The threats and what is done about them are in the [threat note](../security/threat-note-domains.md). Your registrar is not among the two? [Another one](../registrars.md) can be written.
