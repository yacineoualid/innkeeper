# Taxes

How much tax there is on a sale, whose it is, and what a customer pays. It is under **Sales → Taxes** in the console, once you said under **Sales → Seller** who sells.

**Innkeeper is no tax adviser.** It knows the usual rules for hosts in Europe and does the arithmetic. Whether a rule holds for you, somebody has to say who knows your business. The page has a form to [try a sale](#try-a-sale), so that you can go through your cases with them.

What you say here is what [bills](bills.md) use.

## You and the tax office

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
| A firm outside the EU | No tax |
| A consumer outside the EU | No tax, but where you are registered. In the UK, you should be from the first sale on; Switzerland and Norway have limits |

Hosting and all that a program does is an *electronic service*, which is taxed where consumers live. **Work by people**, such as moving a site by hand, is taxed where you are. For a product of the kind *something else*, the box **People do this, and not a program** says which it is.

**Places with rules of their own**, such as the Canary Islands, Heligoland, Åland or Réunion, belong to an EU country, but not to the area of its tax. Innkeeper finds them by the postcode and tells you that it does not know what you owe there.

## Who a customer is

A customer's owners enter their **billing details** in the panel, under **What you have**: whether they buy as a person or as a firm, the name, the address, and a firm's tax number. You can do it for them on the customer's page, if you are an owner or do the billing. As long as there are none, Innkeeper counts them as a consumer in your country, and says that nobody knows where they are.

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

## Try a sale

Enter who buys and an amount, and Innkeeper says what they pay, how much of it is tax, whose tax it is, and what you should look into. Nothing is sold by it.

## Rates

**The standard rates of Europe come with each release**: those of the EU from the [database of the European Commission](https://ec.europa.eu/taxation_customs/tedb/), and those of the UK, Switzerland, Liechtenstein and Norway, each with the day from which it holds. So [keep Innkeeper up to date](updates.md).

**Your own rates** go before those. You need them

- if a rate changes, and no release has it yet. Enter it with the day from which it holds;
- for countries that Innkeeper does not know, such as Australia, or for the states of the USA where you have to collect. Whether hosting is taxed there differs from state to state, and changes;
- if you use the EU's scheme for small enterprises in another country, with a number that ends in EX: enter 0% for that country.

To correct a rate, remove it and enter another. The [audit log](staff-and-roles.md) has both.
