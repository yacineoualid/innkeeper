# Selling domains

Your customers can have a domain with their hosting, without going to somebody else for it. You sell it as a reseller of a **registrar**: that is who may register domains with the registries ([ADR-0053](../adr/0053-domains.md)). It is for a [commercial hosting service](products-and-prices.md).

> **Being built.** Now you can connect your account with a registrar, and set your prices. Ordering a domain comes next.

What you do with domains that you or your customers have already is in [Domains and DNS](domains.md).

## Your account with a registrar

You need an account of your own, with money in it: each domain is paid from that at the moment in which it is registered or renewed. Innkeeper knows two registrars. You can have both.

| | [Openprovider](https://www.openprovider.com/) | [OpenSRS](https://opensrs.com/) |
|---|---|---|
| Good for | Many endings of European countries, `.de` too | North America |
| What you enter here | The name and password of a contact person that you make for Innkeeper alone | Your name as a reseller, and a key |
| What to turn on there | The access under **API**, on the page of that contact person | The address of your server, among those that may call. OpenSRS takes calls from no others |
| For trying out | A place of its own at `cp.sandbox.openprovider.nl`, with another account | A place of its own, *Horizon*, with another key |

**Sales → Domains** connects it. Innkeeper signs in at once, and shows whose account it is and how much money is there. If the registrar does not let it in, the page says what to do. The password or key is kept encrypted, and nobody can read it here again.

**Try it out first**, with an account for that: tick **It is an account for trying out**. Nothing that is registered with it is in the world, and it costs nothing.

Each hour, Innkeeper signs in again and looks how much money is there. If the registrar does not let it in any more, such as after somebody changed the password there, those who do the billing get an email.

**Disconnect** has Innkeeper forget the password or key. Domains that are registered there stay registered. If you connect the same account again later, they go on where they were.

Owners and staff with the role *Billing* can do all of this, and it is in the [audit log](staff-and-roles.md).

## Endings and their prices

An **ending** is what comes after the name, such as `.com`. Under **Sales → Domains**, add those that your customers will want. Innkeeper asks your registrar about each. If you have an account with both, it takes the one that charges less, and you can change that.

**Not every ending can be sold.** Innkeeper sells those for which it knows all that has to be asked:

- those of three letters and more, such as `.com`, `.shop` or `.berlin`, except the ones for members of a trade, such as `.bank`;
- of the countries, for now `.at`, `.be`, `.ch`, `.co`, `.de`, `.eu`, `.io`, `.me`, `.nl` and `.us`.

`.uk` comes after 11 May 2027, when its rules change to those of `.com`. For each ending that it does not add, the page says why.

### Your prices

**Each year costs the same**, the first one too, and so does moving a domain here. If you want the first year to be cheaper, make a [voucher](products-and-prices.md#vouchers). Then the shop says what it costs later in the same sentence.

**To get a domain back** is a price of its own. If a domain [ran out](#what-the-registrar-charges), its owner can still have it back for some weeks. Registrars charge a lot for that, often 50 euros and more. If you leave the price empty, nobody can.

**Have prices proposed**: say how much comes on top of what your registrar charges, in percent and as a fixed sum, and how it is rounded. Innkeeper fills in all prices by that. Look through them, change what you like, and **save**. Nothing changes before that.

Under each ending stands what is left for you of a year: your price without the tax, less what the registrar takes. It is worked out for somebody in your own country who buys for themselves. If the registrar charges in another currency, Innkeeper takes the rate of the European Central Bank.

**On sale** has customers find the ending. They see them in the order of your list, so put the ones first that you want to be seen.

**You sell in other currencies, too?** Choose the currency above the list, and enter the prices for that one. Nothing is converted for your customers.

**Whoever has a domain keeps the price** at which they took it, until you raise it for them: under **More**, **Earlier prices**, as with [other products](renewals.md#another-price-for-those-who-have-it).

### What the registrar charges

Innkeeper asks each day. If an ending on sale costs you more than what is left of your price, those who do the billing get an email, once.

**More**, next to an ending, has all that the registrar charges, and for how long a domain can be had back:

| | |
|---|---|
| **The first year**, **each other year**, **moving one here** | What it takes from your account at that moment |
| **Getting one back** | What it takes once a domain ran out. The next year comes on top. In the first days, many take no more than that year |

OpenSRS does not say what it charges for getting a domain back, nor for how long that is possible. Look it up there before you set a price.
