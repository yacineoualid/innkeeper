# Several firms on one server

You have bought another hosting firm, and it goes on writing its own bills. Or you run two firms, one for each country. Then both can sell here, side by side ([ADR-0069](../adr/0069-several-sellers.md)). Each has its own name, address and tax number, products and prices, vouchers, terms, taxes, bills with numbers of their own, books, bank, account with Stripe, reminders, and shop.

**Nothing is added up over two firms**, anywhere. Each tax office gets the books of its own firm, and a sum of both would be a sum of nothing.

If you want another **name** and no other firm, you need [a brand](brands.md) and nothing of this page. If somebody else is to sell to customers of their own, see [Resellers who sell](resellers-who-sell.md).

## Add a firm

People know whom they buy from by the address. So a firm needs a brand first, with an address of its own.

1. Add [the brand](brands.md#another-brand), and wait until its address leads here.
2. Under **Seller and taxes → Other firms**, choose **Add another firm…**. Enter who it is, and at which brand it sells. That needs your passkey.

**Nobody at that brand may have a product yet.** Contracts do not go from one firm to another with a click: all three sides would have to agree, and Innkeeper cannot know whether they did. If somebody there has a product, an open order, a bill to pay or money with you, the page says who.

From then on, the pages about money say **Sales of** at their top right, and there you choose the firm. All of them show one. The browser keeps which it was, and emails about the sales of a firm say so and lead to its pages.

## What the new one needs

It begins with nothing. Go through these pages for it, as you did for the first:

- **Taxes**, as it may stand otherwise with its tax office;
- **Products**, **Terms** and **Vouchers**. They can have the same names as those of the first;
- **Bills**: how they are numbered, by when they are paid, and in which language and time zone;
- **Ways to pay**: an account at Stripe of its own. One account cannot belong to two firms here, as all that moves there would be in the books of both;
- **Renewals** and **Not paid**: whether bills come by themselves, and what happens if nobody pays;
- **Shop**: the page says what is still missing, and at which address the shop is.

A domain for the first address of new sites is in **Settings → New sites of** *the firm*, one for each. Without one, sites are at `sslip.io`, and never below the domain of the other firm.

**Only the first firm sells domains** for now. Somebody who buys from another one can bring a domain of theirs, and cannot order one here.

## Customers

**A customer buys from the firm that sells at their brand.** Nobody asks them. The page on which they order, the bill and the emails say which it is.

**To have a customer go to another firm**, give them a brand of that firm, on their page. They can go once they have no product and nothing is owed on either side. When you end the last product on their page, say that the project goes on. Then

- their projects and sites go on as they are. Without a product, nobody bills them until you give them one of the new firm;
- what they entered for their bills is asked again, and so is their card. They gave both to the other firm;
- their old bills stay with the firm that wrote them. They still read them in the panel, and you on their page.

**If something comes up later** with the first firm, such as money that a bank takes back, it is in the books of that firm. The customer's page shows both accounts then, and credit is paid out from the one where it is.

## Who sees it

Your staff see all firms, as far as their role goes. A role for one firm alone does not exist yet.

Programs with a key name the firm in `seller_id`. Without it, a call is about the first one ([Programs](programs.md)).

## If a firm stops

Have another one sell at its brand, under **Seller and taxes → Other firms**. The firm stays in the choice, as you have to keep its books for years. It cannot be removed.

The threats and what is done about them are in the [threat note](../security/threat-note-several-sellers.md).
