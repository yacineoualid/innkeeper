# Your first sale

From a new server to a stranger who has ordered hosting, has paid for it, and has a website. The steps take about an hour. What you wait for takes days: Stripe, your lawyer, your tax adviser. So begin with these.

Here, the panel is at `panel.host.example`, and the server's address is `192.0.2.10`.

## Before you sell

**These no program can do for you.** Some take a while, and it is best to have them when you come to step 6.

| What | Why |
|---|---|
| **Ask a tax adviser** which taxes you charge, whether you are a small enterprise, and whether [Innkeeper's bills are enough in your country](bills.md#before-the-first-bill) | A bill that was sent stays for ever |
| **Have a lawyer read** your terms, the privacy notice, the agreement on processing data, and what Innkeeper writes by itself: the order page, the emails, the reminders | [Which texts hosts usually need](products-and-prices.md#which-texts-hosts-usually-need). They depend on your country and on your customers |
| **Make an account at [Stripe](https://stripe.com)**, in the country of your firm | Stripe asks who you are, and allows some ways to pay one by one |
| **Get a relay for emails**, such as one of [these](setup-and-settings.md#what-works-with-which-provider) | The law wants each order confirmed by email, and a new server's own mail often lands in the spam folder |
| **Get a bucket for backups** at another provider than your server's | What is on the server is lost with the server |
| **Decide who looks each day** at orders that wait, at reports of bad pages, and at tickets | The law in the EU wants you to act on a report without delay |
| **Read [what alpha means](../alpha.md)** | Have nothing else on this server that others must not see |

## 1. The server

[Install Innkeeper](first-server.md) on a new server, with a name for the panel. Without one, nobody can pay by card, and the shop stays closed.

In the setup, choose **A hosting business**. Then answer:

- *What is it called?* The server's **host name**, such as `host1.host.example`. Give the address the same name as its reverse DNS, at your hoster;
- *How does it write to you?* Your relay, with an address of your own domain, as your customers see it;
- *Where do backups go?* Your bucket;
- *Who sells?* Who you are.

Once the lights are on, take the [recovery kit](recovery.md), and keep it somewhere else.

## 2. Addresses for new sites

**Settings → New sites → Use a domain of yours…** New sites get a name below it until their own domain leads here. Best is a domain that is used for nothing else ([why](setup-and-settings.md#addresses-for-new-sites)). At the provider of its DNS, add the record that the page shows, and wait until it says **Leads here**.

## 3. A plan and a product

1. **Plans → Start with Small, Medium, Large.** A [plan](plans.md) says what a project may have.
2. **Products and plans.** Add one: a name, the plan *Small*, and a price, such as €6.50 each month. It has the tax in it, if you say so. Choose **On sale**. [More on prices](products-and-prices.md#prices).

A second price for a year brings people who stay, and one bill in place of twelve.

## 4. Who sells

- **Seller and taxes**: your legal name, address, email, telephone number, tax number and bank account. All of it is on your bills.
- **Seller and taxes → Taxes**: how you stand with the tax office. Beside it, **Try a sale** shows with a click what somebody in another country would pay.

## 5. Your texts

**Seller and taxes → Terms.** Publish your terms of service, the privacy notice, and who you are. For *Withdrawal within 14 days*, begin with the EU's model text, which is filled in for you.

## 6. Being paid

- **Seller and taxes → Ways to pay → Connect Stripe…** The page lists the rights that the key needs. [Step by step](cards.md#connect-your-account).
- **Bills → Renewals**: have bills come by themselves. An order says that it renews, so the shop needs this.
- **Bills → Not paid**: have letters go out for bills that are late, and say after how many days a project is suspended. [What happens then](late-bills.md).

## 7. Open the shop

**Orders and shop → Shop** lists what is still missing, with a link to each. When you look at it for the first time, your server begins to install what new sites need: PHP, MariaDB and WordPress's tool. That takes a minute or two. **Wait until *A server that is ready* is done**, or your first customer waits for it.

**As long as it is closed, you can order in it yourself**, and nobody else sees it. Do that once, with a card of yours, up to the website. Then take the order back: it shows you how that goes, too.

Then choose **Open the shop…**. It is at `https://panel.host.example/store`. Put a link to it on your own website.

## 8. The first customer

You get an email. In **Orders and shop**, the order stands on top. If there is something strange about it, it [waits for you](shop.md#orders-that-wait-for-you). Otherwise the site was there some seconds after the click, and there is nothing for you to do.

They have a panel of their own, with their website, their bills, and a form to write to you. What they write is under [**Tickets**](support.md).

## Then, each week

| Where | What |
|---|---|
| **Orders and shop** | Orders that wait. Better each day |
| **Tickets** | What your customers ask. Better each day |
| **Tickets → Abuse reports** | What is wrong with a page here. Better each day |
| **Bills → Payments** | Load your bank's file, if anybody pays by transfer |
| **Bills → Not paid** | Who is late, and whether you say *more time* |
| **Numbers** | [How it goes](numbers.md) |
| **Alerts**, and **Security → Advice** | What is wrong with the server, and what could be better |

Each quarter, **Numbers → Books** has [the figures for your tax office](bills.md#the-figures), and an archive for your bookkeeper.

## If something is wrong

| What | What to do |
|---|---|
| The shop cannot be opened | Its list names what is missing, and leads there |
| "The panel has no address with https yet" | The panel needs [an address](installation.md#the-panels-address) with a certificate |
| There are no fields for the card | Some program in the browser blocks Stripe, or the key has a problem: **Seller and taxes → Ways to pay → Check the key** |
| An order waits, and nothing seems wrong with it | It says why. **Accept it**, and look at [which orders wait](shop.md#orders-that-wait-for-you) |
| The site does not come | The order's line says how far it is. Most often, no server is ready for sites: see **Servers** |
| A payment is at Stripe, and not here | Innkeeper asks each minute. **Ask Stripe now**. If it belongs to nobody, it is in a list under **Bills → Payments** |
| A customer has no email from you | **Settings → What this server sends** says whether the relay takes them |
