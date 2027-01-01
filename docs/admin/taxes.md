# Taxes

How much tax there is on a sale, whose it is, and what a customer pays. It is under **Seller and taxes → Taxes** in the console, once you said under **Seller and taxes** who sells.

**Innkeeper is no tax adviser.** It knows the usual rules for hosts in Europe and does the arithmetic. Whether a rule holds for you, somebody has to say who knows your business. The page has a form to [try a sale](#try-a-sale), so that you can go through your cases with them.

What you say here is what [bills](bills.md) use.

## You and the tax office

The page says what holds, each rule in a sentence, such as *You charge 19% VAT in Germany*. **Change…** beside one changes that one alone. As long as nobody has said how you stand at home, the page asks for that first.

| Question | What it does |
|---|---|
| **I charge tax** | You are registered. Buyers in your country pay its tax |
| **I am a small enterprise** | You are let off, and charge none at home. Your invoices say so in a sentence. For Germany, Austria and France, Innkeeper suggests one; check its words, as they change with the law |
| **There is no such tax** | For hosts where hosting is not taxed |
| **The One-Stop-Shop of the EU** | You charge consumers in other EU countries the tax of *their* country, and report all of it in one place |
| **Other countries where you are registered** | Consumers there pay that country's tax, such as in the UK, in Switzerland or in Norway |

**The limit of 10,000 euros.** A host in the EU may charge consumers in other EU countries the tax of home, as long as all such sales are not more than 10,000 euros a year, this year and last. Work by people does not count. From 1 January 2027, whoever registers for the One-Stop-Shop has left that behind. Innkeeper [counts it](bills.md#the-limit-of-10000-euros), tells you in time, and charges the right tax with the sale that goes over it.

**A small enterprise** should ask before it registers for the One-Stop-Shop: for those sales it is no longer let off.

## Who pays what

For a host in the EU:

| Who buys | What they pay |
|---|---|
| Anybody in your country | The tax of your country |
| A consumer in another EU country | The tax of your country; with the One-Stop-Shop, that of theirs |
| A firm in another EU country with a good VAT number | No tax: it pays it itself, and the invoice says *Reverse charge* |
| The same firm without one | As a consumer |
| A firm outside the EU | No tax. For the USA, see [below](#buyers-in-the-usa) |
| A consumer outside the EU | No tax, but where you are registered. In the UK, you should be from the first sale on; Switzerland and Norway have limits |

Hosting and all that a program does is an *electronic service*, which is taxed where consumers live. **Work by people**, such as moving a site by hand, is taxed where you are. For a product of the kind *something else*, the box **People do this, and not a program** says which it is.

**Places with rules of their own**, such as the Canary Islands, Heligoland, Åland or Réunion, belong to an EU country, but not to the area of its tax. Innkeeper finds them by the postcode and tells you that it does not know what you owe there.

## Who a customer is

A customer's owners enter their **billing details** in the panel, under **Bills**, at *What your bills say*: whether they buy as a person or as a firm, the name, the address, and a firm's tax number. You can do it for them on the customer's page, if you are an owner or do the billing. As long as there are none, Innkeeper counts them as a consumer in your country, and says that nobody knows where they are.

**A VAT number of the EU is checked** with the Commission's service [VIES](https://ec.europa.eu/taxation_customs/vies/), which asks the tax office of that country. Innkeeper sends the number, and yours, so that there is proof of the question. It keeps the answer with the name, the address, the time and the number of the question.

| It says | What it means |
|---|---|
| **Good** | The firm pays the tax itself. Compare the name that the tax office has with the one on the bill: the check is worth something only if it is the same firm |
| **Not valid** | It pays with tax, as consumers do, and its owners get an email. Some firms have to ask their tax office first to have the number registered for business in other countries |
| **Being checked** | The tax office does not answer now, which happens every day somewhere. Innkeeper asks again by itself, for some weeks. Until then the firm pays with tax |
| **Accepted** | Somebody of your staff took it as good, with a reason. If it was not, the tax is yours to pay |

Another name, country or number has it checked anew. Numbers of the UK, Switzerland, Norway and other countries are not checked. There, what counts is that the buyer is a firm, so look at their papers if you do not know them.

What a customer has shows what they pay with their own tax: *€4.20 a month, without tax*.

## What a price means

- **A price with tax in it is what every consumer pays**, wherever they live. Five euros are five euros in Berlin and in Budapest. As the tax inside differs, so does what is left for you: 4.20 of a consumer in Germany, 3.94 of one in Hungary.
- **Who pays no tax to you pays that price less the tax of your country.** A firm in France pays 4.20.
- **A price without tax is the same for all**, and the tax comes on top.

Consumers in the EU and in the UK have to be shown prices with the tax in them.

## Buyers in the USA

There, each state decides whether hosting is taxed, and counties and cities add their part. Whether you have to charge it depends on where you are registered, which you have to be once you sell enough in a state. **Whether that is so for you is a question for a tax adviser.**

If your account at Stripe is [connected](cards.md), Stripe can say what the tax is:

1. **At Stripe**, under [Tax](https://dashboard.stripe.com/tax/registrations), enter the address of your firm, and the states in which you are registered. Stripe tells you when your sales in a state come near its limit.
2. **Give the key the two rights** for it: *Tax Calculations, Transactions* (Write), and *Tax Settings, Registrations* (Read).
3. **In Innkeeper**, under *Seller and taxes → Taxes*, choose *Change…* beside *Buyers in the USA*, and then *Have Stripe say the taxes*.

From then on, Innkeeper asks Stripe for each bill to a buyer in the USA, and tells it of the bill and of each credit note afterwards. So the reports there are complete, whichever way your customers pay. Stripe [takes about half a dollar](https://stripe.com/tax/pricing) for each bill in a state where you are registered.

- **The tax comes on top** of the price, as is usual there. Wherever a price is shown, it says *plus sales tax*. The bill names each place with its rate. Some states let a part of hosting off, so the bill also says on how much of it the tax is.
- **If Stripe does not answer, there is no bill yet.** A bill does not change once it is written, so a wrong tax could not be mended. Innkeeper tries again by itself each hour with those that come by themselves, and you get an email if it does not work.
- **Stripe finds the place by the ZIP code.** If it does not know the address, the bill waits until the billing details are right.
- **A firm that sells your hosting on**, or a charity, pays no sales tax if it sends you a certificate. Enter its number in the billing details, and **accept it by hand** with where the certificate is.
- **Such bills have no data for programs**: the European format knows none of these taxes.
- **Work by people** is taxed at your place if you are in the EU or the UK and the buyer is a consumer. Otherwise Stripe says what it is, which is mostly nothing.
- **A paper that Stripe does not take** for its reports is in a list on the same page. That happens rarely, such as after 90 days without your server. The bill itself is right.

Without Stripe, enter the rate of your state under [Rates](#rates), for the buyers there.

## Try a sale

Beside the rules are those who are worth a look: somebody at home, somebody in another country of the EU, a firm there, and somebody outside. Choose one, and Innkeeper says what they pay for one of your products, how much of it is tax, whose tax it is, and what you should look into. **Somebody else…** asks for the country, the postcode, the amount and whether it is a firm. Nothing is sold by it.

## Rates

**The standard rates of Europe come with each release**: those of the EU from the [database of the European Commission](https://ec.europa.eu/taxation_customs/tedb/), and those of the UK, Switzerland, Liechtenstein and Norway, each with the day from which it holds. So [keep Innkeeper up to date](updates.md).

**Rates of your own** go before those: **Add one…** enters one. You need them

- if a rate changes, and no release has it yet. Enter it with the day from which it holds;
- for countries that Innkeeper does not know, such as Australia, or for the states of the USA where you have to collect, if [Stripe does not say it](#buyers-in-the-usa). Whether hosting is taxed there differs from state to state, and changes;
- if you use the EU's scheme for small enterprises in another country, with a number that ends in EX: enter 0% for that country.

To correct a rate, remove it and enter another. The [audit log](staff-and-roles.md) has both.
