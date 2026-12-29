# 0067. Several names

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P4 on 2026-12-28
- **Date**: 2026-12-29

## Context

The ninth slice of the [P4 plan](../p4-plan.md#9-several-names-m). A host has bought another host and keeps its name. Or a reseller has customers who are not to read who is behind it (slice 10). One installation then has to look like several.

WHM has [logos, colours, an icon and links to help pages](https://docs.cpanel.net/whm/cpanel/customization/) for cPanel, which a host can let resellers set, and names for a reseller's name servers. The panel is at the server's address for all of them.

### What is there

- **Every customer reads our name**: the logo and the tab of the panel, the page for signing in, the passkey's question, and some forty sentences such as *Innkeeper keeps the last seven backups*.
- **The host's name** is in the shop, the bills, the emails and the status page. One function answers who hosts a customer (`reports.HostFor`). It takes the customer already, and has one answer for all.
- **One address** for everything: the panel, the shop, the help pages, `/pay`, `/status` and `/report`. It comes from the installer. The control plane never looks which address a browser came to.
- **One sender** for all emails, from the one relay, and **one list of name servers**.
- **The setup wizard asks for a brand colour.** Nothing reads it.

A search through all code found where a name, an address or a colour reaches somebody who is not on the staff: about 150 places. Most of them go through few doors: all emails through one function, all colours through seven roles, all names through one other function.

### What a trial showed

| | |
|---|---|
| **Colours.** A host gives one. The app needs seven roles of it in each theme, and each has a least contrast to what is around it. How often can they not be found? | For none of 140,608 colours, in steps of five for red, green and blue: 281,216 looks, all of them above 4.5 to 1 for text and 3 to 1 for edges. For 59 in 100, the main colour had to become lighter or darker in one of the themes. Yellow gets a dark gold on white, and stays as it is in the dark theme |
| **How much of the app is painted in the brand's colours** | Seven roles in 84 places. A stylesheet of 14 lines changes all |

### Passkeys

A passkey belongs to a domain, and works nowhere else. There is a way to share one among several domains, [Related Origin Requests](https://web.dev/articles/webauthn-related-origin-requests): the first domain publishes a list of the others. Chrome takes five names from such a list, and Firefox did not know it in January 2026, says that page. Above all, everybody can read the list, and it would say whose names belong together. Auth0, which signs people in for many firms, gives each domain [passkeys of its own](https://auth0.com/docs/customize/custom-domains/multiple-custom-domains/passkeys).

## Decision

### What a brand is

1. **A brand is how the host looks to some of its customers**: a name, a look, an address for the panel, an email address to write to, a sender, names for the name servers, and whether it has a shop. **Every customer belongs to exactly one.**
2. **The first one is there already**: the installation itself, with the address from the installer and the name of the seller. Whoever enters nothing sees what they see today, and nothing asks for more. It can have a logo and a colour like any other.
3. **Console → Brands**, for owners and administrators. The page of a customer says which brand is theirs. New ones get the brand at whose address they order, or the one that the staff choose.
4. **The console stays Innkeeper's**, and is at the first address only.

### Its address

5. **A brand has a host name of its own**, such as `panel.example.net`, and everything that is for customers and visitors is there: panel, shop, help, `/pay`, `/status`, `/report`. The page of the brand shows the record to enter where the domain's DNS is, and looks whether it leads here, as for [new sites](0051-the-shop.md).
6. **The main server's edge learns these names with its settings**, and hands their requests to the control plane by the same door as today. Certificates come with the first visitor, for these names only. The first address stays in the edge's own file, so the console can be reached whatever happens to the rest.
7. **The control plane reads the brand from the address**, once, before anything else. Nobody can say it in a request. An address that is no brand's does not get that far.
8. **No customer can have such a name**, nor one below it, as with the panel's name today.

### Its people

9. **An account belongs to one brand** (Q1). Passkeys, sessions, the way back in, the email address: each brand has its own. Somebody who is a customer of two of them has two accounts, as they would at two hosts, and neither knows of the other. So a session of one address is worth nothing at another, and nothing on a page can say more than its brand.
10. **The staff are in the first.** At the other addresses, there is nobody with a role on the staff. Whoever takes over the domain of a brand gets no hold on the console.
11. **A customer can move to another brand.** Its people get an email with a link to make a passkey at the new address, since the old ones do not work there. The page says so before.
12. **Looking at a customer's panel** (ADR-0034) shows it in the look of their brand, at the first address.

### Its look

13. **One colour, and the rest is worked out**: seven roles for each theme, made from that colour in steps that look even (OKLCH), until each has its contrast. The page shows both themes before anybody saves. If a colour is close to the red of what deletes, the page says so.
14. **A logo for light and one for dark ground, and an icon**, as PNG or JPEG (Q3). The server reads the picture and writes it anew, so nothing else that was in the file reaches a browser. Without a logo, the name is there in letters; without an icon, its first letter on the colour.
15. **The page has its look from its first moment**: the control plane writes title, icons and stylesheet into it by the address. The rule for what a page may load stays as strict as it is.
16. **Our name goes from what customers read.** Sentences say *we* or *the panel*. This holds for the first brand, too: whoever has a website somewhere knows their host, and not the program that the host runs. The console keeps it.
17. **A line at the foot, *Runs on Innkeeper***, leads to the source code. One click turns it off for a brand, and it costs nothing (Q2).

### What goes out

18. **Emails**: the name and the address to answer to are the brand's, and all links lead to its address. One place sees to it, through which every email goes, and not each text. So one that somebody forgets cannot name another.
19. **The sender** is an address of the brand's, through the relay that is there or one of its own (Q4). *Send a test* shows whether it is taken. Without a sender, the brand's name comes with the address of the first.
20. **Name servers**: a brand can have names of its own, such as `ns1.example.net`, for the same servers. The zones of its customers have them, and so have the domains that they register. The page shows the address that each name has to lead to, and looks whether it does: only then are the names used, as otherwise the domains would be gone. A domain counts as led here by any of our names.
21. **The page for suspended projects** leads to the brand's page for reports. The status page is at each brand's address, with its name. The copy in the bucket (ADR-0055) is that of the first.
22. **News and help pages** are for all brands, or for those that one chooses. A mailbox that tickets come from is one brand's, or for all if somebody says so: customers see its address in every answer.
23. **The shop of another brand** is closed until somebody opens it, and then sells what is on sale, in the name of the brand. A bill has the brand's name at the top, as a trade name, and below it who sells, as the law wants it. That is the same for all until slice 11.

### What is not hidden

24. **A brand is a name, and no secret.** Whoever looks closely finds out: the servers have one IP address and one name of their own, which mail and FTP programs use and every email has in its headers; the seller is on the bill; certificates are listed in public. Names that only technicians meet stay ours: headers such as `X-Innkeeper-Spam`, the folder `.innkeeper`, the record `_innkeeper` that proves whose a domain is. The guide says all this.

## Questions (decided as recommended, 2026-12-28)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **One account for all brands, or one for each?** | (a) One for each. (b) One account with passkeys for each address. | **(a)**. With (b), every page that shows something about a person has to think of what it may say at this address, for ever. With (a), what holds customers apart holds brands apart. Few people are with two brands of one host, and those would wonder how the second one knows them. |
| Q2 | **Does our name stay somewhere?** | (a) A line at the foot, which one can turn off. (b) Nowhere. (c) Always. | **(a)**. Whoever changes the program has to offer its source to those who use it over a network (section 13 of our [licence](../../LICENSE)), and the line does that. Whoever does not change it may leave it out, and white label is what resellers come for. |
| Q3 | **SVG for logos?** | (a) No: PNG and JPEG, written anew. (b) SVG, too, cleaned. | **(a)**. An SVG is a document that can have programs in it, and cleaning one is a race. A PNG of 1,000 pixels is sharp at the size of a logo. cPanel takes SVG only, so whoever comes from there has to save theirs in another format once. |
| Q4 | **May a brand have a relay of its own?** | (a) Yes, if somebody enters one. (b) Only another sender. | **(a)**. A relay takes senders of domains that its owner has shown to be theirs. A reseller's domain is seldom in the host's account. |

## Pull requests

Each on top of the one before, as before.

1. This design.
2. **Addresses and people**: brands in the control plane, the address of a request, an account for each brand, signing in, the edge, a customer's brand.
3. **The look**: colour, logo, icon, the pages by the address, *Console → Brands*, our name out of what customers read.
4. **What goes out**: emails, relay, links, name servers, news, help, tickets, status, suspended sites, the shop.
5. **Threat note, guide, browser test, server checks**: two brands beside each other, on Ubuntu and AlmaLinux.

## Not in this slice

- **Resellers** who run a brand themselves: slice 10. **A seller for each brand**, with products, terms, taxes and books: slice 11.
- **Fonts, texts and stylesheets of one's own.** A stylesheet can hide what the law wants to be seen, and breaks with each version. Colours and a logo are what people ask for first.
- **A copy of the status page for each brand** in the bucket.
- **Names for the mail server for each brand.** It has one certificate and one name that the other servers of the world check it by.

## Consequences

- Every request has a brand. Code that writes a link or a name has to ask for whom, and the tests with two brands show who forgot.
- The person who works for a host and is a customer of its second brand has two accounts.
- Slice 10 needs little for the look of resellers: a reseller gets a brand.
- Whoever has given a colour in the wizard sees it used for the first time.

## Alternatives considered

- **An installation for each brand.** Clean, and what hosts do today with WHMCS. It means as many updates, backups, relays and logins for the staff as there are brands, and servers cannot be shared.
- **Brands as a part of the address** (`panel.example.com/blue`). No DNS and no certificates. But a passkey asks with the domain's name, and that is what everybody would see.
- **Only a logo and a colour**, with one address. It is what WHM has, and it is no white label: the first thing that a customer sees is where they sign in.
