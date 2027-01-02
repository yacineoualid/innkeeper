# The shop

People order hosting for themselves, and pay for it, on pages of your panel at `/store` ([ADR-0051](../adr/0051-the-shop.md)). It is for a [commercial hosting service](products-and-prices.md), and closed until you open it.

## Before you open it to everybody

Everybody on the Internet can order then, and some of them want nothing good. Innkeeper has what it takes against that: orders with something strange about them [wait for you](#orders-that-wait-for-you), new customers [begin small](customers.md#new-customers), a bank's warning [stops a project](cards.md#if-a-bank-warns-you) at once, domains [have to be shown](customers.md#whose-domain-it-is), projects [do not reach each other](customers.md#what-projects-reach-of-each-other), and anybody can [report](reports.md) what is wrong. What it cannot do for you:

- **Look every day** at the orders that wait, and at the reports. The law in the EU wants you to act on a report without delay.
- **Enter where others reach you**, for [authorities and customers](reports.md#where-others-reach-you).
- **Have a lawyer read** your terms, and the texts that Innkeeper brings along.
- **Keep [backups](backups.md) elsewhere**, as always.
- **Know that this is an [alpha](../alpha.md).** Nobody from outside has tried yet to break out of a project. Until somebody has, which is to be before `v0.3.0`, have nothing else on this server that others must not see.

## What it needs

**Orders and shop → Shop** lists what has to be there, and what of it is missing, with a link to where you see to it. As long as something is missing that nobody can do without, it cannot be opened.

| | What |
|---|---|
| **Nobody can do without** | Who sells, with an email address, and in the EU and the UK a telephone number. How you stand with the tax office. Hosting on sale, with a price in your currency. A bank account or Stripe, with which real money moves. An email relay, as the law wants each order confirmed. A name for the panel, so that browsers warn nobody. A server for sites that answers. [Bills that come by themselves](renewals.md), as an order says that it renews. Terms of service, and a privacy notice |
| **In the EU and the UK, too** | How consumers withdraw, and who you are |
| **Better with it** | An agreement on processing data, a word on accessibility, all of it in German and English, [a domain for the addresses of new sites](setup-and-settings.md#addresses-for-new-sites), a place for backups, and a server that is ready: with PHP, MariaDB and the tool that installs WordPress |

The list looks at whether a text is there, and not at what it says.

Your servers get ready as soon as you look at this page for the first time, and stay so as long as the shop is open. That takes a minute or two on a new server, and the first order does not wait for it.

## Opening and closing it

**Open the shop…**, on the same page, has everybody find it at the address that stands there. Owners and staff with the role *Billing* can open and close it. Both are in the [audit log](staff-and-roles.md).

**Try it out first.** As long as it is closed, the same staff can order in it, and nobody else sees it. With a [Stripe account for trying out](cards.md), no real money moves. The customer and the bill of such an order are real, and the list of orders says *without real money*.

**Your texts stay.** They hold for your customers whether the shop is open or not, so each page before the panel leads to them, such as the one to sign in.

**Closing it** has new orders end at once. Those that somebody is paying at that moment are accepted, or [wait for you](#orders-that-wait-for-you).

## Your own site

You can link from your site straight to the order of one product. Open the shop, and copy the link of the button *Order* of a product. Two things can be added to it:

| Added to the link | What it does |
|---|---|
| `period=year`, or `month`, `quarter`, `half_year`, `two_years`, `three_years` | How often it is paid is chosen already |
| `voucher=WELCOME` | The [voucher](products-and-prices.md#vouchers) is entered already |

For example: `https://panel.example.com/store/order/PRODUCT?language=en&period=year&voucher=WELCOME`. If something in a link does not hold any more, the page says so, and people can order without it.

## What people see

- **The products that are on sale**, by the month or by the year, with what is in them, the price, the fee at the beginning, and what a longer period costs by the month. Prices have the tax that a consumer in your country pays, except in countries where shops show prices without it. Below them stands what goes with each website. Innkeeper writes there only what is so: that there is a copy each night, for example, only if you have [a place for backups](backups.md).
- **Whether their name is still free**, if you [sell domains](selling-domains.md). They enter it on the first page.
- **One page to order**, in four parts: their site and its domain, who they are, how they pay, and the order itself. What they pay now stands beside it all the time, and there they choose how often they pay, and enter a [voucher](products-and-prices.md#vouchers). On a phone, the sum is a line at the bottom. No account and no password. Somebody who orders for a firm enters its name and VAT number, and the sum follows [the taxes](taxes.md) of who they are and where.
- **How their site begins**: with WordPress, with the website that they have, or empty. WordPress is offered if the [plan](plans.md) has room for it. The second is for those who come from a host with cPanel: they [bring their site themselves](moving-here.md#8-customers-bring-their-sites-themselves), if you let them.
- **Their domain**: one that they have, a new one if you [sell domains](selling-domains.md#in-the-shop-together-with-hosting), or none for now.
- **Right above the button**, all that they agree to: what it is, what it costs now and later, that it renews by itself, and how it ends. The law of the EU wants it there, with a button that says *Order with obligation to pay*.
- **Your texts** at the foot of each page, a way to [cancel](renewals.md) and to [withdraw](#withdrawing), and where to write with a question. At the top stand your name or your logo, in [your colour](brands.md), and the ways to help pages, news, the [status page](status-page.md) and the panel.

It is in German and English. People get the one of their browser, and can switch. Bills and emails come in the same one. A product or a text that you have in one language only is shown in that one.

## What an order becomes

| How they pay | What happens |
|---|---|
| **Card**, or another way that is done at once | The order is accepted. They are a [customer](customers.md) with that product, have a bill that is paid, and get three emails: the confirmation with your texts as files, the bill, and the invitation to their panel. Their site is [made at once](#the-site-is-there) |
| **Direct debit** | The same. The money comes about a week later. If their bank does not pay it, the project of somebody who is new is [suspended](late-bills.md) at once, until they pay in another way. If you do not want to go ahead without the money, turn on **Wait for the money of direct debits** |
| **Transfer** | They are a customer with a bill to pay. Their site is made once you have [entered the money](bills.md). Until then, they cannot make a project, or change to another product. If none comes in 14 days, the order lapses: a credit note takes back the bill, and they get an email |

- **Nobody is a customer before that.** Somebody who fills in the page and does not pay is in no list of customers, and leaves no number missing in your books. After a day, what they entered is deleted, and after a week the order itself.
- **They pay what the page showed.** If you change a price or a tax meanwhile, nothing is ordered, and the page shows the new one.
- **One order is one bill**, however often somebody clicks, and also if the line is cut in the middle.
- **Whoever orders twice is two customers.** Both can belong to [one account](#their-account).
- **What they paid with is kept** for the bills that come, as the page says. They can remove it in the panel.

## The site is there

After the order, the page shows a door whose light comes on while their site is being made, and each step: their place on the server, the site, WordPress, the certificate. Meanwhile, they can set up [their account](#their-account) beside it. Then it has the address, and a button that opens the site. An email says the same, for those who closed the page. In our lab, a WordPress was there 8 to 13 seconds after the click, and an empty site after 3. A real authority for certificates takes a few seconds more.

| | |
|---|---|
| **The project** | It has the plan of what they ordered. Its name comes from their domain, or is made up. If the plan has room for more projects, they make the others in the panel |
| **WordPress** | In the language of the order, with the newest version. They sign in to it from their panel, and get no password for it |
| **The address** | One [below your domain](setup-and-settings.md#addresses-for-new-sites), until theirs leads here |
| **Their domain** | If it leads to the server already, they have to [show that it is theirs](customers.md#whose-domain-it-is): the page and the email have the record for it. If not, the page and the email say what they have to enter in the DNS of their domain. An empty site answers there as soon as that is done. WordPress has its address in its content, so they move it with one click [in the panel](wordpress.md) |

**Whoever brings a website** gets an empty site at first. The page and the email then lead to the page of the project where they bring it, and say to leave the domain as it is until the site is here.

A domain that another project has already is left out, and you hear of it: the site is there without it.

If they ordered a new domain with it, that is registered now, and the page shows [how far it is](selling-domains.md#what-happens-then). WordPress moves there by itself.

**If something goes wrong**, it is tried again, in the first hour every half minute, and then every ten minutes. After ten minutes, the page tells them that it takes longer and that their order is safe, and an email goes to your staff. The order in the list says what is wrong. You need not do anything else once the cause is gone: the site is made then.

## Their account

While the site is being made, the same page offers whoever ordered to set up their access to the panel. It says what a [passkey](staff-and-roles.md#your-passkeys-and-sessions) is, as there is no password. That is offered for a day after the payment. The invitation in the email leads to the same, also later and on another device, for 7 days. If they pay by transfer, it holds for 7 days from the day on which the money came.

**Nobody has shown yet that the address is theirs.** Somebody may have mistyped it. So until they open the link in the email, in the browser in which they are signed in:

- the panel asks them to, on every page, and lets them enter another address;
- the address does not let anybody [back in](customers.md#when-somebody-has-lost-their-passkeys) who has lost their passkeys;
- it keeps nobody else from it: whoever really has the address makes an account of their own with it.

If they enter another address, it is theirs once they have opened a link that goes there. Their bills go there from then on, and the confirmation of their order and its bill are sent once more.

Whoever orders again with the same address signs in, and has both in one panel.

## Withdrawing

Consumers in the EU, its neighbours and the UK can withdraw from an order within 14 days, without a reason. The law of the EU wants a button for it on every page, that works without signing in. Innkeeper has it if you are in one of these countries, or if one of your [texts](products-and-prices.md#withdrawal-within-14-days) says how to withdraw.

| Where | What happens |
|---|---|
| **In the panel**, under **What you have**, with **Withdraw from it** beside what they have | They see what comes back. With *Confirm withdrawal*, it is over at once |
| **On the page `/withdraw`**, linked at the foot of the shop, the panel and the sign-in page. The email that confirms an order leads there, too | It asks for a name, the contract and an email address, and nothing else. A receipt goes out at once, with their words, the day and the time. The contract ends **a day later** |

**Put a link to the page on your own website, too**: `https://panel.example.com/withdraw`, with the words *Vertrag widerrufen* or *Withdraw from contract here*. It has to stand out.

**What follows:**

1. The product ends, with the extras for its project. The [project is suspended](suspending.md), and its people read why. Its data stays for a while and [can be taken along](backups.md#taking-data-along), as after [any other end](renewals.md#removing-projects-whose-product-has-ended).
2. A credit note takes back the bill: all of the fee at the beginning, and the price for the days from the withdrawal on. The day on which they withdraw is free, too.
3. The money goes back to the card or account from which it came. If a direct debit is still on its way, it goes back once it is here.
4. They get an email with all of that.

**A [domain](selling-domains.md#ending-a-domain-and-withdrawing-from-one) that was ordered with it** is a contract of its own, and goes on, unless they named the number of the order on the page `/withdraw`. If they withdraw from it, it goes back to its registry a day later.

**The days until they withdraw** are paid only if they asked you to begin at once. The shop has them tick that. If you want to give all of it back, turn on **Withdrawing within 14 days**, under **Bills → Renewals → How it works here**.

**Why a day later?** Whoever knows an address and a name must not be able to take a site down. So the owners get an email at once, and can say **That was not us** in the panel. Then it goes on, and you hear of it. The day on which it came in is the one that counts, so nobody pays more because of it.

**What needs you** is under **Bills → Renewals**, as **Withdrawals that need you**, and in an email:

- **It is not clear what they mean**, or Innkeeper finds nothing from which they could withdraw. If it is a customer's, choose **Carry it out…** and what they mean. It is worked out as of the day on which it came in, however late you read it. If nothing fits, answer them. A firm or somebody who is too late can still [end it](renewals.md#ending).
- **They paid by transfer.** Innkeeper cannot send one. Send the sum by the day that it says, which is 14 days after the withdrawal, and write it down with [**Pay credit out…**](bills.md#payments).
- **They wrote or called instead.** That counts, too. On the customer's page, choose **Withdraw…** for them, on the same day if you can.

The last day is the 14th after the order. If that is a Saturday or Sunday, it is the Monday. Innkeeper does not know public holidays: if one is the last day, the next working day still counts.

### Renewals in the UK

For contracts with consumers in the UK since 1 January 2027, the 14 days [begin again](https://www.legislation.gov.uk/ukpga/2024/13/section/265) with each renewal of a year or more, and with the first full price after a [voucher](products-and-prices.md) that lowered the price at the beginning. Innkeeper writes to them on that day, in an email of its own, as [the law wants](https://www.legislation.gov.uk/ukpga/2024/13/section/266). For that, you need a [mail relay](setup-and-settings.md). If the email could not go out, they can withdraw for a year longer, and pay nothing for the days until then.

## Ordering more

Whoever is a customer already orders in the panel, under **What you have**, where *Something more* has what is on sale. That is there for a customer's owners as long as the shop is open. The list and the prices are those of the shop, with the taxes that this customer pays, and in the language of their bills. The page asks for nothing that you know already: neither who they are, nor how they pay, nor for a tick for a text to which they have agreed.

- **They have it at once**, with one click. The site is made as after an order in the shop.
- **The bill is paid by itself** with the card or account that they keep. If they keep none, they pay it like any other. If it is not paid, it is a [late bill](late-bills.md).
- **A confirmation comes by email**, and consumers can [withdraw](#withdrawing) from this order, too.

They cannot order anything while a project of theirs is suspended because of a bill, while their first order waits for its transfer, or [after a restore](renewals.md#after-a-restore) until bills are on again. The page says so.

Whoever orders in the shop itself, without signing in, becomes a second customer. Both can belong to one account.

## Orders that wait for you

Some people pay with the card of somebody else, and want to send spam or keep a false page of a bank. So before Innkeeper accepts an order, it looks for something strange about it. If there is nothing, all goes on as described above, in the same seconds. If there is, the order **waits for you**: it is paid, and nothing was made yet. You get an email, and it stands on top of **Orders and shop → Orders**, lit up, with what is strange about it, and with the day on which the money goes back if nobody decides.

| One of these is enough | Two of these |
|---|---|
| Stripe takes the payment for more dangerous than usual | The card is from another country than the address |
| The bank says that the number on the back of the card is wrong | It is a prepaid card |
| The email address is one that people use for a day | The bank has another postcode for the card |
| It is the third order within a day from the same internet connection or with the same card, under another name | Three tries to pay were refused before |
| The domain has the name of a bank or a firm in it that false pages like to use | |
| Somebody with this card took a payment back through their bank, or a [bank warned](cards.md#if-a-bank-warns-you) of it, or the card is on [your list](#from-whom-you-take-nothing) | |

None of these proves anything. A present for somebody abroad is paid with a foreign card, too. So look at the whole: does the name fit the email address, and the domain what they want to do? If you are not sure, write to them.

- **Accept it**, and it goes on as any other. They get their confirmation, and their site is made.
- **Refuse it…** asks once more, and then the money goes back at once. They get an email with that, and with your address for questions. They do not read why. You can also have the shop take nothing from them any more. Stripe keeps its fee for the payment.
- **If you do nothing**, you are reminded after a day. After a week, the money goes back by itself.

Whoever ordered reads on their page and in an email that the order has arrived, and that somebody looks at it first. As long as nobody has, they can cancel it there. If they pay by direct debit, the money goes back once it is here.

**Which first orders wait** is up to you, under **Shop**: those with something strange about them, all of them, or none. The page counts how many waited in the last 90 days, and how many of them you accepted. If you accept nearly all of them, nothing is wrong with that: it takes one click each.

Whoever is a customer already and [orders more](#ordering-more) does not wait, nor does somebody who pays by transfer: their site is made only once you have entered the money.

Whomever you accept is still a [new customer](customers.md#new-customers) for 30 days, as everybody from the shop is. They send less mail, and Innkeeper looks closer.

### From whom you take nothing

At the foot of the page *Shop* is a list of email addresses, domains of them, networks and cards. Who fits it cannot order: they read to whom they can write. That a card is on it shows only once somebody has paid with it, so that order waits for you.

An entry ends after a year, unless you choose **For good**. A year is long enough for those who try it out, and people change their internet connection, so that somebody else has the old one. You cannot enter domains at which very many people have their address, such as gmail.com.

**Whoever tries out cards** is held back without you: after ten refused tries, an order is over, and nobody can order from that connection for a day.

### What is kept, and who hears of it

Innkeeper asks nobody about the people who order. Stripe judges each payment anyway, and Innkeeper reads what it says. The list of email addresses for a day comes with Innkeeper.

A week after you refused an order, what they entered is deleted, here and at Stripe. What stays is the number of the order, the sum, what was strange, and what you put on your list. Say in your privacy notice that you look at orders in this way.

## Orders

**Orders and shop → Orders** has all of them, with what was ordered, by whom and when, how each stands, and its sum. Beside them stands whether your shop is open, and how many things it still needs. Orders that nobody paid are gone from the list after a week.

| It says | What it means |
|---|---|
| **Accepted** | They are a customer. The customer and the bill are linked. As long as their site is not there, it says so, and what it waits for |
| **Debit on its way** | You chose to wait for the money, and it is not there yet |
| **Waits for a transfer** | The bill is with them. It is among your [bills](bills.md) |
| **Not paid** | Somebody is at it, or left. If a card was refused, it says why |
| **Nobody paid** | It is over |
| **Lapsed** | No transfer came in 14 days |
| **Not accepted** | You refused it, or they cancelled it before you looked. It says what became of the money |
| **Look at it** | Money came that does not fit the order, for example after it was over. It says what to do. That should not happen |

## What it does not do yet

- Extras for a project, such as more room, cannot be ordered yet. You [give them](products-and-prices.md) to a customer.
- A product whose first period costs nothing cannot be ordered.
- Strangers can order a [domain](selling-domains.md) only together with hosting. Customers order one alone, in their panel.

The threats and what is done about them are in the [threat note](../security/threat-note-shop.md).
