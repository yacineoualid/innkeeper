# Brands

You have bought another host and keep its name. Or you sell under two names, one for shops and one for schools. Then one Innkeeper can look like several ([ADR-0067](../adr/0067-several-names.md)). Each brand has a name, a look and an address of its own, and its customers find nothing of the others.

**Settings → Brands** in the console is for owners and administrators.

**The first brand is there already.** It is this installation itself, at the address that you sign in at. If you need only one, you can still give it a colour and a logo here. Nothing else changes, and nothing asks you for more.

## How it looks

**Colour and logo → Change…** has all of it:

- **One colour is enough**, such as that of your logo. Everything else follows from it, for the light and the dark theme, so that people can read it. You see both before you save. Yellow, for example, gets a darker gold on white. If your colour is close to the red of what deletes, the page says so: people click there faster than they should.
- **A logo**, and one for dark ground if yours is dark. PNG or JPEG, at most 1 MB. If you have it as SVG only, save it as PNG once, at least 110 pixels high. Without a logo, your name stands there in letters.
- **An icon** for the browser's tab: a square. Without one, it is the first letter of your name on your colour.

**The console keeps our look.** Your customers' panel, the shop and all public pages have yours.

At the foot of the pages stands *Runs on Innkeeper*, with a link to the source code. One click turns it off. If you have changed the program, [its licence](../../LICENSE) wants you to offer your source to those who use it here, and a line at the foot is a good place for that.

## Another brand

**Add a brand…** asks for

| | |
|---|---|
| **Name** | What its customers read everywhere: in the panel, in emails, on bills, and when their browser asks for a passkey |
| **Address of its panel** | A host name for this alone, such as `panel.example.net` |
| **Where its customers write to** | An email address that they see. Empty for the one that you use now |

Then the page shows **the record to enter** where the DNS of that domain is, and says once it leads here. The first visitor gets it a certificate. Everything for customers and visitors is at that address: the panel, the shop, the help pages, the status page, and links to pay.

**Your own panel needs a name first.** If you still open it with the server's address and a port, run the [installer](installation.md) again with `--domain`.

### Emails

They have the brand's name, a door in its colour, and links to its address from the first moment. The address that they come from is still yours, until you enter another under **Emails**, such as `hello@example.net`.

- Your relay has to be allowed to send for that domain, and [SPF and DKIM](mail.md) have to be right. **Send a test** shows whether it arrives.
- If the domain belongs to somebody else's account, tick **It has a relay of its own**, and enter that one.
- If its emails fail, the page says so, and [Advice](advice.md) does, too. Meanwhile nothing goes out under your own address instead.

### Name servers

Your name servers can have names of the brand's own, such as `ns1.example.net` and `ns2.example.net`. They are the same servers. Enter the names under **Name servers**, and the page shows where each has to lead.

**You can use them only once they do.** From then on, the domains of its customers have these names and no others: in their records, in what the panel tells them to enter, and at the registry for domains that you register. If a domain leads here by your own names already, it goes on working. Your customer can change that where the domain is registered, whenever they like.

If the names lie below the domain that they serve, the registry has to know their addresses, too (*glue*). Enter them where the domain is registered.

### Its shop

It is closed until you turn on **Shop**. Then it sells what is on sale with you, and is open while yours is. Its customers order from the brand, and belong to it from then on.

**You are still the one who sells.** A bill has the brand's name at the top, and below it your firm with address and tax number, as the law wants it. If another firm is to sell there, with prices, taxes and books of its own, see [Several firms](several-firms.md).

### Help, news, and the support

- **Help pages and news** are for all brands, or for those that you tick when you write them.
- **A mailbox of the support** is one brand's. Its customers see its address in every answer. If a neutral address is fine for all of them, say so at the mailbox. Without one, answers name the address of the brand under **Name and address**.
- **The status page** is at `/status/` on each address, with the brand's name. The copy in a bucket, for when the server is away, has the name of the first.

## Who belongs to which

A customer has one brand. Whoever orders at its address gets it, and the page of a customer has a card **Brand** for all others.

**Each brand has accounts of its own.** Whoever is your customer under two names has two accounts, and neither page says that there is another. That is so because a passkey belongs to an address: the browser offers one of `panel.example.net` nowhere else.

**You and your staff sign in at the first address only.** At all others, nobody can do what the staff do, whoever they are.

### Give a customer another brand

On the customer's page, under **How the panel looks for them**. Their projects, sites, mail and bills stay as they are. But **their people need new passkeys**: each gets an email with a link to make one at the new address. The page tells you first, and says whom no email reaches.

If one of their people belongs to another customer, too, who stays, that person has two accounts from then on: the old one, and one at the new address.

The names of their name servers change with it. If they entered your names somewhere, both go on working.

## Change its address, or remove it

**Another address** makes all passkeys of its people worthless, and everybody gets an email with a link for a new one. Links in old emails lead nowhere then, unless you let the old name go on leading to the new one elsewhere. So choose an address that can stay.

The address of the first brand comes from the [installer](installation.md).

**Remove…** works once nobody belongs to the brand: no customer, no account, and no mailbox of the support. If somebody is ordering there, wait a day.

## What it does not hide

A brand is a name, and no secret. Whoever looks closely finds out that two of them are one host:

- your servers have **one IP address** and one name of their own. Programs for mail and FTP use it, and every email that a customer sends has it in its headers;
- **your firm is on the bill**, in the imprint and in the terms;
- **certificates are listed in public**, each with its name;
- **your terms and other texts are the same** for all. Look through them: if a text names the address of your panel, customers of another brand read it. The model text for withdrawing does, as the law wants to know where one can;
- in a few places that only technicians see, the name is ours: the header `X-Innkeeper-Spam`, the folder `.innkeeper` in a project, the record `_innkeeper` that proves whose a domain is.

If two firms must not be connected at all, for example because you have promised it, use an installation for each.

The threats and what is done about them are in the [threat note](../security/threat-note-brands.md).
