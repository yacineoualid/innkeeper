# 0051. The shop

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P3 on 2026-12-26
- **Date**: 2026-12-27

## Context

A host can sell, bill, collect and suspend since slices 1 to 6 of [P3's plan](../p3-plan.md). But each customer is still entered by hand: somebody of the staff writes the name, gives the product, and sends an invitation. Slice 7 lets people order for themselves, at any hour, and has their site online a minute later.

It is the first page of Innkeeper that is made for strangers. So it has to explain itself, the law has much to say about it, and people with bad intentions will look for it. What to do about those is slice 8, and no host should open a shop to everybody before that.

### What others do

| Where | What |
|---|---|
| [WHMCS](https://raw.githubusercontent.com/WHMCS/orderforms-standard_cart/master/checkout.tpl) | Name, phone, two lines of address, a tax number and two fields for a password, before the card. By default, [somebody has to approve an order](https://docs.whmcs.com/9-1/products/product-tutorials/automatically-provision-services/) before anything is made |
| [Hostinger](https://www.hostinger.com/tutorials/how-to-buy-hosting-from-hostinger/) | An email address and the payment. The rest comes after it. A tester had a site [after four minutes](https://www.techradar.com/au/pro/website-hosting/hostinger-in-60-minutes-learn-from-these-rookie-mistakes) |
| [SiteGround](https://www.siteground.com/hosting-prices.md) | Wants a domain. Its own guide says to make one up if you have none |
| **Why people leave** ([Baymard](https://baymard.com/lists/cart-abandonment-rate)) | Costs that come up late (40 %), having to make an account (18 %), too long (17 %), no sum to be seen (12 %). [Eight fields are enough](https://baymard.com/blog/checkout-flow-average-form-fields); the average has eleven |
| **Passkeys** | Nearly every telephone and most computers [can make one](https://www.corbado.com/passkey-benchmark-2026/web-passkey-readiness.md). But people [give up](https://www.passkeycentral.org/design-guidelines/optional-patterns/new-account-creation-with-a-passkey) if the question comes without a word before it |
| **Addresses for new sites** | Google's list of dangerous sites once had [all of statichost.eu](https://www.statichost.eu/blog/google-safe-browsing/) on it for six hours, for the page of one customer |
| **Vouchers** | In FOSSBilling, [orders at the same moment](https://api.osv.dev/v1/vulns/CVE-2026-43927) could use one more often than it allowed. In WHMCS, [changing a voucher](https://docs.whmcs.com/9-1/products/promotions/) changes what was promised to those who have it |

### What the law wants

| Where | What |
|---|---|
| **EU, the button** | It has to say that an order costs money: "[order with obligation to pay](https://publications.europa.eu/resource/celex/02011L0083-20220528)", "[zahlungspflichtig bestellen](https://dejure.org/gesetze/BGB/312j.html)". Only [the words on the button](https://publications.europa.eu/resource/celex/62021CJ0249) count. With other words, the consumer owes nothing |
| **EU, right above it** | What it is, the whole price with tax, for each period and by the month, how long it binds, and how it ends |
| **EU, the confirmation** | [All of it by email](https://dejure.org/gesetze/BGB/312f.html), before the service begins. [A link is not enough](https://publications.europa.eu/resource/celex/62011CJ0049) |
| **EU, withdrawing** | 14 days, without a reason. Since 19 June 2026 [with a button](https://dejure.org/gesetze/BGB/356a.html): "Vertrag widerrufen", then "Widerruf bestätigen". It asks for a name, the contract and an address for the receipt, and [must work without signing in](https://dserver.bundestag.de/btd/21/018/2101856.pdf). It has to be on every page, and to stand out |
| **EU, beginning before that** | Only if the consumer [asks for it](https://dejure.org/gesetze/BGB/357a.html) with a tick of their own. Then the days until they withdraw are paid. Without the tick, or without the information, they owe nothing |
| **UK** | From [1 January 2027](https://www.legislation.gov.uk/uksi/2026/1365/made), subscriptions have [rules of their own](https://assets.publishing.service.gov.uk/media/6b198c6032c9f5eec411ecb6/subscription-contracts-rules-guidance.pdf): the main facts together and next to the button, and 14 days to withdraw also after each renewal of a year or more. The [first price that is shown](https://www.legislation.gov.uk/ukpga/2024/13/section/230) has all fees in it |
| **USA** | The terms [before the card](https://www.law.cornell.edu/uscode/text/15/8403), and in California [a consent of its own](https://codes.findlaw.com/ca/business-and-professions-code/bpc-sect-17602/) to the renewal. The proof is kept for three years at least |
| **EU, accessibility** | [Shops for consumers](https://dejure.org/gesetze/BFSG/3.html) must be usable by everybody since June 2025, and [say how they are](https://www.gesetze-im-internet.de/bfsg/anlage_3.html). Hosts with fewer than ten people and up to two million euros are left out |
| **Prices crossed out** | The rule about the lowest price of 30 days is [for goods](https://publications.europa.eu/resource/celex/52021XC1229%2806%29), and not for services |

A lawyer should read the order page, the emails and the usual words before `v0.3.0`, with the others of P3.

### How long it takes until a site is there

Measured on 27 December 2026 on a full installation in our lab (Ubuntu 24.04, 4 processors), from the first call until the site answered with WordPress and a certificate of a test authority:

| | Seconds |
|---|---|
| The first project on a new server | 55, of which 35 are for installing PHP and MariaDB |
| The second to the fourth | 6, 6 and 8 |

So a minute is enough, if the server has what it needs before the first customer comes. A real authority for certificates takes a few seconds more.

Measured again once it was built, on the same day and in the same lab, from the click on *Order with obligation to pay* until the site answered: 12.5 and 11 seconds with WordPress, 3.3 without.

## Decision

### The shop

1. **Console → Sales → Shop** opens and closes it. Before that, the page lists what is missing: who sells, a product on sale, a way to pay, the email relay, the texts, and a server that is ready. What nobody can do without cannot be skipped. The rest is advice.

   Refined while building it: bills that come by themselves are needed, too, as each order says that it renews by itself. As long as the shop is closed, the staff who may change sales can order in it, also with a Stripe account for trying out. The customer and the bill of such an order are real, and the money is not.
2. **`/store` shows the products on sale**, with their prices, the fee at the beginning next to them, and what is in them. Whoever is not signed in and looks at a price sees it as a consumer in the host's country pays it.
3. **A link leads straight to one product**, with a period and a voucher: `/store/order/PRODUCT?period=year&voucher=HELLO`. So a host with a site of their own needs nothing of our shop but that link. If something in a link does not hold any more, the page says so.
4. **In German and English** (Q5). Products and the host's own texts can have both. What is missing in one is shown in the other.
5. **Each of the host's texts says what it is**: the terms, the privacy notice, how to withdraw, who the host is, accessibility. So the shop knows which to link at the foot of each page, which to ask for, and which to attach to the confirmation. For withdrawing, Innkeeper offers the model text of the EU, as it is a text of the law with blanks to fill in.

### One page

6. **The order is one page**: what, how often it is paid, how the site begins, who you are, how you pay, and the sum. The sum stands beside it all the time, with the tax, and with what comes after the first period.
7. **Email, name, street, postcode, city, country**: that is what a bill and a contract need, and browsers fill it in. A firm adds its name and tax number. No telephone number and no password. The voucher is behind a link, so that nobody goes looking for one.
8. **The page is a page of its own**, like the one for paying ([ADR-0049](0049-cards-and-other-ways-to-pay.md), decision 6). It has Stripe's fields on it, so it has nothing of the panel, and the browser lets it call one service of the control plane and no other.

   Refined while building it: so is the whole shop, `shop.html`, as strangers need nothing of the panel. Only the address for ordering, `/store/order/…`, lets Stripe's program in. All links between the pages load a new one, so that the rules of each hold.
9. **How the site begins**: with WordPress, or empty. With a domain that they have, or with an address of the host's until they have one. Buying a domain comes with slice 9.
10. **Right above the button** stands all that the law wants there, in one block and without a link: the product, the sum for the period and by the month, the fee, what it costs later, that it renews by itself, and how it ends. The button says *Order with obligation to pay*.
11. **Two ticks at most, and nobody sets them beforehand**: the terms, and for consumers in the EU and the UK, that it is to begin at once. In the USA, the second is the consent to the renewal. Innkeeper keeps the words, the time and the address from which they came.

### From the click to the contract

12. **An order is not a customer.** Until the money is there or on its way, it is a row of its own: no customer, no bill, and no number that is missing later in the books. If nobody pays, it is deleted after 7 days, with all that was entered.

    Refined while building it: it can be paid for 24 hours. Then Innkeeper ends its payment at Stripe, so that nobody pays for something that is gone, and lets go of who it was. If somebody pays in that very moment, the order is accepted. Whoever changes something on the page places another order, and the payment of the first one is ended before.
13. **With the payment, all of it happens in one transaction**: the customer with their billing details, what they agreed to, the product, the bill, and the payment for it. The names of all of these are made up before Stripe hears of the order. So a payment that comes back after the line was cut finds its order, and there is one customer and one bill, whatever is clicked how often.
14. **What the page shows is what is paid.** It sends the sum that it shows. If a price, a tax or a voucher has changed since, nothing is ordered, and the page says what is different.
15. **Whoever pays by transfer is a customer at once**, and has the bill, as firms need one to pay at all. The site comes with the money. If none comes in 14 days, the order lapses: a credit note takes the bill back, and they hear of it.

    Refined while building it: until the money is there, they cannot make a project in the panel either, and what they ordered cannot become something else. Otherwise somebody has hosting for two weeks and never pays, or keeps what the order became after it has lapsed.
16. **A direct debit that is on its way counts as paid** (Q2), as in [ADR-0050](0050-when-somebody-does-not-pay.md). The host can choose to wait for the money, which takes about a week. If the bank does not pay it, the project of a new customer is suspended on the same day.
17. **An email confirms the order** before anything is made: what was agreed, the texts of that day as files, how to withdraw, and what they ticked.

### Then the site is there

18. **The page shows what happens**: paid, project, site, certificate, WordPress, each as it is done, and then the address. It has a secret address of its own, which works in any browser, as banking apps come back to another one than they left. It signs nobody in. An email says when the site is ready.

    Refined while building it: a domain that does not lead here yet goes to the site once that is there, so that nothing waits for it. The page and the email say what to enter in its DNS. An empty site is at the domain as soon as that leads here. WordPress stays at the first address until its owner moves it with a click in the panel, as the address is in its content.
19. **The account comes after the payment** (Q1). While the site is being made, the page says what a passkey is, and offers to make one. The link in the email leads to the same. So nobody has to think of a password in the middle of buying something, and nobody is lost whose device cannot make one.

    Refined while building it: the page of the order leads to the page of the invitation, which speaks the language of the order. The page of the order itself makes no passkeys, as Stripe's program is beside it. It offers this for a day, and only for what is paid.
20. **An address that nobody has confirmed is no proof.** Somebody may have mistyped it. So getting back in by email works only for an address whose owner has clicked on a link in an email. Until then, the panel asks for it, and lets them correct it.

    Refined while building it: they click on the link while they are signed in, so that nobody can have a stranger confirm an address for them. An address that nobody has confirmed belongs to nobody: whoever really has it can make an account with it. This changes [ADR-0009](0009-identity-passkeys-and-sessions.md), decision 1: addresses are unique among those that are confirmed. All accounts from before count as confirmed. Everybody can now change their address in the same way. If a mistyped one is corrected, the bills go to the right one, and the confirmation and the bill are sent again.
21. **The server gets ready before the shop opens**: PHP, MariaDB and WordPress are there when the first order comes.

    Refined while building it: every server for sites gets ready when somebody looks at the page *Shop*, and Innkeeper looks after it every hour as long as the shop is open. The list of what a shop needs has it among the advice, as an order on a server that is not ready only takes longer.
22. **An address for new sites** (Q4): until a customer's own domain leads here, the site has one like `quiet-otter.sites.example.com`. The host sets the domain, best one that is used for nothing else, as what strangers put there falls back on it. The names are made up, so that nobody gets `paypal.`. Search engines are told not to list them. Without a domain, it stays the address at sslip.io.

    Refined while building it: this is for every new site, and not only for those from the shop. It holds once Innkeeper has seen that all names below the domain lead to the server; until then, and if that ends, new sites are at sslip.io. If the domain's DNS is here, one certificate is for all of them, so names do not appear in the public lists of certificates either. No name is given twice.
23. **If something goes wrong**, it is tried again, the staff hear of it, and the page says that the money is safe.

    Refined while building it: the staff hear after ten minutes, once, by email, and the order says what it waits for.

### Vouchers

24. **A voucher** takes some percent or an amount off, or the fee at the beginning. It holds for the first period, for some, or for as long as they have it. The host can limit it: to products and periods, to a number of uses, to days, to new customers.
25. **What it promises cannot be changed**, only stopped. Whoever has it keeps it. Uses are counted while it is locked.
    Refined while building it: a voucher with a number of uses is kept for an order for one hour. Whoever pays later than that has it all the same, as it was promised to them. Whoever tries ten codes that do not exist waits.
26. **The price on the bill is the lower one**, and the line says why. So what comes back when somebody ends early, and all taxes, are counted from what was really paid.
27. **The page says what it costs later**: "€3.25 for the first month, then €6.50 a month". A voucher goes with the product that was ordered: whoever changes to another one pays its price.

### Withdrawing

28. **A page `/withdraw`**, "Vertrag widerrufen", like the one for cancelling. The link stands out at the foot of every page of the shop, the panel and the sign-in page. It has the three fields of the law, and *Confirm withdrawal*. The receipt goes out at once, with the words, the day and the time.

    Refined while building it: the page is there if the seller's country has this law, or if one of the host's texts says how to withdraw. In English, the link has the words of the directive, *Withdraw from contract here*. The receipt says nothing about whether there is such a contract. The email that confirms an order says until when they can withdraw, and leads to the page with the number of the order filled in.
29. **In the panel**, *What you have* has the same for 14 days, without any fields.
30. **What follows**: the contract ends, the project is suspended, and the money goes back to where it came from, less the days that they had it, if they asked for it to begin at once (Q3). The fee at the beginning comes back in full. The data can be taken along, as in ADR-0050.

    Refined while building it: the day on which they withdraw is free, as it is not over then. What had not been paid is only taken back. A direct debit that is still on its way goes back once it is here. If they paid by transfer, or if the service refuses, the staff hear by when to send the money. If the last of the 14 days is a Saturday or a Sunday, it is the Monday.
31. **Somebody who only knows the address cannot take a site down.** A withdrawal from the page without a sign-in counts from the moment it comes in. But the project stops a day later, and the owners can say that it was not them. If it is not clear which contract is meant, the staff get it.

    Refined while building it: the number of an order is enough to know which one is meant, also from another address, as only whoever ordered has it. The letters about it go to the address that the contract has. The staff can carry one out later, as of the day on which it came in.
32. **For consumers in the UK**, the 14 days begin again with each renewal of a year or more, and with the first full price after a lower one at the beginning. An email of its own says so on that day.

    Refined while building it: that is how [the law](https://www.legislation.gov.uk/ukpga/2024/13/section/266) wants it: on the first day, and with nothing else in it. Without the email, they can withdraw for a year longer, and owe nothing for the days until then. It holds for contracts since 1 January 2027.

### Whoever is a customer already

33. **They order in the panel**, from the same list. One page says what it costs, with the same words above the button, and one click orders it. As with a bigger plan, they have it at once, and the bill is paid by itself or with the link.

    Refined while building it: the page speaks the language of their bills, as the words above the button are a part of the contract. They tick only what they have not agreed to yet. Nobody orders more while a bill is so late that a project is suspended. Extras for a project are not in the list yet, as they end and renew with it.

## Questions for the owner (decided as recommended, 2026-12-27)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **When is the account made?** | (a) After the payment, while the site is being made. (b) Before it, as the prototype has it. | **(a)**. It is the most common reason to leave after the price, and a passkey needs a word of explanation. If somebody never makes one, they still have their site, the bills and a link in an email. |
| Q2 | **Does a direct debit begin at once?** | (a) Yes, and the host can choose to wait. (b) Only once the money is there. | **(a)**. A week of waiting is not what people order. What a bad one can cost is a week of a small project. |
| Q3 | **What comes back when somebody withdraws?** | (a) All but the days that they had it. (b) All. | **(a)**, as the law has it, and the host can choose (b). |
| Q4 | **Which address does a new site get?** | (a) One of the host's, with a made-up name. (b) One that the customer chooses. (c) That of sslip.io only. | **(a)**. With (b), somebody takes `paypal.sites.example.com`. With (c), all sites hang on a service that somebody else runs, and that shares its limits with the world. |
| Q5 | **In which languages is the shop?** | (a) German and English, as bills and letters are. (b) More of them now. | **(a)**. Every word of an order page is a word of the law. More come with P7, with people who read them. |

## How

- `internal/shop` has the orders, with the contract `innkeeper.shop.v1`. Its `ShopService` is for everybody, and the only one that the order page may call. The staff's part is `OrderService`.
- **A second page beside the panel** (`shop.html`), built like `pay.html`, with rules of its own from `internal/core`.
- **The sum comes from the same code as bills do**: the page asks for a price, and gets what `internal/billing` would write today. An order keeps the lines, and the bill is written from them.
- `payment_attempts` stays for bills. Until an order is accepted, its payment stands in the order. With the acceptance, it becomes an attempt like others, and is booked in the one place that books.
- **Watching**: the run that asks Stripe what is new also looks at orders that somebody has not come back to.
- Calls without a sign-in are limited for each address, those for vouchers most of all. Card testers are for slice 8, but the page allows few tries for each order from the start.

## Pull requests

1. This design.
2. **Vouchers**: making them, giving something with one, what bills say.
3. **Texts and products in two languages**, what each text is, and the page *Shop* with what is missing.
4. **Ordering**: what it costs, the order, paying, and the customer that comes of it, in the control plane.
5. **The shop's pages**: what is on sale, the order page, and the orders in the console.
6. **Addresses for new sites**, below a domain of the host's.
7. **The site is there**: how it begins, what is made, the page that shows it, a server that is ready.
8. **The account**: a passkey after the payment, and confirmed addresses.
9. **Withdrawing**.
10. **After a restore**: who may give numbers to bills.
11. **Ordering as a customer**, in the panel.
12. Threat note, guide, accessibility, browser test, server checks, and the seconds from paying to a live site: 8 to 10 in the lab with WordPress.

## Not in this slice

- **Orders that look wrong** (slice 8), and **domains** (slice 9).
- **Buttons of Apple and Google above the form.** Both ways to pay are among Stripe's fields. A button that orders without ours would need the words of the law on it.
- **What costs nothing at the beginning**, such as a first month for free without a fee. There is no payment then, and so nobody would know with what the second month is paid.
- **Reminders to those who left the page.** In Germany they need a consent of their own.
- **A shop inside another site**, in a frame. The link does it for now.
- **Free trials** (after slice 8), **quotes, gift cards, affiliates** (P7).
- **How the shop looks**, beyond the host's name. Colours and a logo come with themes in P7.

## Consequences

- The host has to have texts before the shop can open. That takes longer than everything else, and we cannot do it for them.
- **A restore closes the shop.** The database does not know the bills since the backup, and new ones would get their numbers. So until somebody has looked at the numbers and turned bills on again, only the staff can do what takes a bill or a credit note. Whoever has just paid sees that their payment is on its way. Orders from after the backup are gone. Their payments are on the staff's list, with the number of the order.
- Two pages load Stripe's program instead of one. Both are cut off from the panel.
- An order that is paid by transfer and lapses leaves a bill and a credit note in the books. That is right, as a bill was sent.
- Someone who orders with somebody else's email address makes that person get an email. It says what to do.

## Alternatives considered

- **A customer and a bill for every order**, paid or not, as others have it. The books would be full of bills that nobody will pay, each with a number that has to be explained.
- **Stripe's own order page** (Checkout). It is quick to build. But it does not know our taxes, our vouchers and our words above the button, and each other payment service would need another one.
- **Several steps.** One page or three make [little difference](https://baymard.com/blog/checkout-flow-average-form-fields); the number of fields does. One page shows the sum all the time, and is easier to get right for somebody who cannot see it.
- **The site first, and the payment later.** That is a free trial, which needs slice 8.
