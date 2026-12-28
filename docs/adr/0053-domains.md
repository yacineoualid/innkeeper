# 0053. Domains

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P3 on 2026-12-26
- **Date**: 2026-12-27

## Context

The ninth slice of the [P3 plan](../p3-plan.md). In [the shop](0051-the-shop.md), a site gets a domain that somebody has already, or an address of the host's. Most people who order their first site have no domain. So they go to somebody else for one, change its records there, and wait.

After this slice, they enter a name, see what it costs, and have it with the site: registered, with its DNS here, signed, and with a certificate. A host sells domains as a reseller of a registrar, with an account of their own.

### What the two registrars are like

Read in their references, and not tried yet: that needs an account for trying out at each, which is the owner's to open.

| | [Openprovider](https://developer.openprovider.com/) | [OpenSRS](https://domains.opensrs.guide/docs/overview) |
|---|---|---|
| Language | JSON | XML, signed with a key |
| Signing in | A name and a password give a token for [48 hours](https://developer.openprovider.com/get-started.html). It has [limits](https://openprovider.help/books/api-integrations/page/what-are-openprovider-api-calls-limits), such as 30 tokens a minute | Each call has a [signature](https://domains.opensrs.guide/docs/overview). The server's address has to be [allowed at OpenSRS first](https://domains.opensrs.guide/docs/quickstart) |
| For trying out | A [separate account](https://openprovider.help/books/api-integrations/page/sandbox-testing-environment). Moving domains cannot be tried there | *Horizon*, with a key of its own. [Getting back an expired domain](https://domains.opensrs.guide/docs/redeem-domain) cannot be tried there |
| Prices | All endings in one list, with those for getting a domain back, and for how many days one can | [One domain at a time](https://domains.opensrs.guide/docs/get_price), and none for getting one back |
| What an ending needs besides | It says so itself, for each ending | [A page to read](https://domains.opensrs.guide/docs/tld) |
| When a domain has to be renewed | By a [date of its own](https://openprovider.help/books/quick-start/page/renewal-policies-in-openprovider), which can be earlier than the registry's. With its renewing off, it ends the domain on that day | By the registry's date |
| A renewal by mistake | Cannot be undone | Cannot happen twice: the call says [the year that it ends now](https://domains.opensrs.guide/docs/renew-domain) |
| Given back in the first days | [No money back](https://openprovider.help/books/quick-start/page/renewal-policies-in-openprovider), as a rule | [Money back](https://domains.opensrs.guide/docs/revoke-domain), if the registry gives some |
| Keys of DNSSEC | The whole key, of any kind that the ending allows | [A list of kinds](https://domains.opensrs.guide/docs/set_dnssec_info) that does not name ours (ECDSA with P-256) |
| `.de` | As the others | [Renews by itself](https://support.opensrs.com/support/solutions/articles/201000063535), and a reseller has to prove that the holder wants it to end |

### What the rules want

- **ICANN**, for `.com` and all others of three letters and more:
  - [Two reminders](https://www.icann.org/en/contracted-parties/consensus-policies/expired-registration-recovery-policy/expired-registration-recovery-policy-21-02-2024-en) before a domain runs out, about a month and about a week ahead, and one within five days after. The registrar has to send them. What a renewal costs, a late one, and getting a domain back has to stand on the site of whoever sells, and also how people are warned.
  - The holder has to [confirm their address](https://www.icann.org/en/system/files/files/registrar-accreditation-agreement-21jan24-en.htm) within 15 days, also after a domain has moved or has another holder. Otherwise the registrar looks at it by hand, or switches the domain off.
  - Who sells for a registrar must name them when asked, link to the holders' [rights and duties](https://www.icann.org/en/system/files/files/registrar-accreditation-agreement-21jan24-en.htm), and not pretend to be one. ICANN's logo is not for them.
  - Both of these are from ICANN's agreement with registrars as it has been since January 2024. (While building it: we read that text on 2026-12-28. What it added is about misuse of domains, and is the duty of the registrar, who passes on to a host what it needs. We found no newer agreement, and no date for new rules about moving.)
  - The old registrar can [refuse a move](https://www.icann.org/resources/pages/transfer-policy-2024-02-21-en) in the first 60 days, and after a change of the holder. The code to move has to be there within five days. A move adds a year.
  - [What is asked of a holder](https://www.icann.org/resources/pages/registration-data-policy-2024-02-21-en): name, address, telephone and email. Nobody needs separate contacts any more.
- **Germany**: since 2026, DENIC wants holders with doubtful data to [prove who they are](https://www.denic.de/en/products/holder-data-verification/mail-received/), within days, through whoever sold them the domain. After a domain is deleted, only its last holder can [have it back](https://www.denic.de/en/products/de-domains/deletion/redemption-grace-period/) for 30 days.
- **The United Kingdom**: on [11 May 2027](https://registrars.nominet.uk/registry/dot-uk/faq/), `.uk` changes to codes for moving, and to the same times as `.com`. Until then, it moves in a way that nobody else has.
- **Whoever withdraws** from a contract pays by days. Only for a service that is done in full at the beginning, for a price of its own, can the whole be asked, [says the EU's court](https://www.vzhh.de/sites/default/files/medien/176/dokumente/Parship-Wertersatz-Urteil-EuGH-C-641-19.pdf) (C-641/19, paragraph 32). We found no judgment on domains.

## Decision

### The registrar

1. **The host has an account at Openprovider or OpenSRS, or at both.** *Console → Sales → Domains* connects it. Innkeeper signs in, and shows whose account it is, how much money is in it, and whether it is for trying out. The password or key is sealed like other secrets, and nobody can read it again.
2. **A registrar is a small interface**: what is free, what it costs, register, move, renew, get back, the holder, the name servers, the keys of DNSSEC, the lock, the code, and what the account has. Two rules hold for whoever writes another one: what was asked for may have happened although no answer came, so look before asking again; and what is not there says so, instead of pretending. (While building it: before somebody pays, a registrar is asked whether the holder fits, without a call. Openprovider wants the number of a house in each address, and we do not know how to tell OpenSRS of a citizenship for `.eu`.)
3. **With an account for trying out**, nothing is registered in the world. Such domains are on sale for the staff alone, while the shop is closed, and are marked.
4. **How much money is left there** is on the page. If it does not reach for what renews within 30 days, the staff get an email. An order that fails for it is not lost: it waits, the staff hear of it at once, and it goes on by itself.

### What is on sale

5. **An ending, such as `.com`, is a product** of a kind of its own, with a price for a year. So all that is there for products holds for it: taxes, bills, renewals, a higher price with its notice, vouchers, and ending it.
6. **One price for each year** (Q1). The first year costs what the others do, and so does moving a domain here, which adds a year. Whoever wants the first year to be cheaper makes a voucher for it, and then the page says right beside it what it costs later.
7. **What the registrar charges** is read each night, and stands next to the price, with what is left of it in the host's currency. If a price is lower than what the registrar takes, the page says so. **A rule** makes a proposal for each ending: a part on top, a fixed sum, and how it is rounded. The host looks at the list, and takes it over with one click. (While building it: what is proposed stands in the fields, and counts once it is saved. What is left is worked out for somebody at home who buys for themselves, from the dearest of registering, renewing and moving. If the registrar takes another currency, the rate of the European Central Bank is taken. The staff get one email for each ending on sale that costs more than what is left of its price.)
8. **An ending can be sold if Innkeeper knows all that it needs** (Q5). Most need nothing but a holder. Where more is asked, such as what ties somebody to the USA for `.us`, or a citizenship for `.eu`, Innkeeper has the question, or does not offer the ending and says why. How it moves, and for how long somebody can get it back, comes from the registrar, or from a table where they have none. (While building it: with an account at both registrars, the one that takes less gets the ending, and the host can choose the other. OpenSRS does not say what getting a domain back costs, nor for how long it can be had.)
9. **Getting an expired domain back** costs more at every registry. The host has a price for that, too. (While building it: without one, nobody can get theirs back.) All prices stand on a page of the shop, with the name of the registrar, and the link to the holders' rights that ICANN wants.

### Finding one

10. **One field** in the shop and in the panel. It shows the name with the endings that the host put first, what each costs, and whether it is free. Whoever enters an ending sees that one on top. (While building it: names have letters from a to z, digits and hyphens. Others, such as *ü*, are written as *ue*, and the page says so. Each registry wants something else for such names, so they come later.)
11. **Nobody hears what people look for**, but for the registrar who is asked. Innkeeper writes no searched name down, neither in the database nor in the log. Many believe that names are bought away from under them, and here nobody could.
12. **Each network has a limit**, as each search costs questions at the registrar. The answers are kept for a minute. (While building it: 30 at once, and then one every five seconds. All together can ask twice a second, as registrars close the account of whoever asks too often.)
13. **Names that cost more** than others of their ending (*premium*) are shown as that, and are not sold. Their price differs from name to name and from year to year. The host can register one by hand, and take it over (27).

### Ordering

14. **The domain is a part of the same order** as the hosting: one page, one payment, one bill with two lines. A customer orders more in the panel, for one of their projects, or to lead elsewhere. The shop sells no domain without hosting to strangers (Q6). (While building it: each of the two has its own part of what stands above the button, as each has its own price and period, and one sum below both. A voucher goes to the hosting if it is for that, and otherwise to the domain. A name in a link to the order page stands behind the `#`, which no browser sends.)
15. **Who orders is the holder**, with name, address, email and a telephone number, which registries want. Somebody else can be entered. What an ending asks besides is a question on the same page. (While building it: the contract about a domain is between its holder and the registrar. [Openprovider](https://openprovider.help/books/quick-start/page/obligations-for-resellers) and [OpenSRS](https://opensrs.com/contract/) want each holder to agree to theirs, and in many countries the registry has terms, too. So there is a tick for that, with the links, and the order keeps it with the domain, the holder and the day. The page says who the registrar is, and links to [ICANN's page](https://www.icann.org/resources/pages/benefits-2013-09-16-en) on the rights of holders.)
16. **It is registered once the order is accepted**, and not before. Orders with something strange about them [wait](0052-strangers.md), as a domain cannot be given back. So does one whose money is on its way, if the host wants that for sites. (While building it: customers who order in the panel have it at once, and pay the bill like any other. As each domain costs the host something right away, nobody can have more than three whose first bill is not paid.)
17. **First written down, then asked, then looked at.** If an answer is missing, Innkeeper looks whether the domain is in the host's account, and never asks for it a second time without that. (While building it: it looks before the first time, too. So a domain is not registered twice either if the database was put back from a backup.)
18. **If somebody else was faster**, the money for the domain goes back by itself, with an email that says so. The site is there all the same, at its other address. (While building it: if another bill of theirs is open, the money pays that first, as with a withdrawal. The same happens if two order one name here: whose order was accepted first has it. And if no project came of the hosting, the domain has nowhere to lead, so it is not registered either.)
19. **The DNS is there first.** Some registries look whether the name servers answer before they give out a domain. So the zone is made, then the domain is registered, and then come the records of the site and of mail, and the certificate. The zone is signed, and its key goes to the registry, where the registrar takes it. If it does not, the domain works all the same, and the page says that it is not protected. (In [ADR-0036](0036-dns.md), Q3, new domains are not signed by themselves, as nobody would think of the registrar when they leave. Here Innkeeper does.) Nobody has to show that the domain is theirs: that it was registered here is the proof. (While building it: somebody else may have entered the name here before, for a site or its DNS, without having the domain. That does not stand in the way, as the registry knows that nobody has it. Once it is registered, their entries go, and they hear of it. Only if they have mail for it, or if the host has it in a project of their own, has the host to look first. A WordPress that was ordered together with the domain begins at its address below the host's domain, so nobody waits for the registry to see it. It moves to the domain by itself once a visitor would see it there, for a day at most. One that somebody moved elsewhere meanwhile stays there.)

### Having one

20. **Domains belong to a customer**, and the DNS of each to one of their projects. The panel has a page *Domains* with all of them: until when, where each leads, and what is to do.
21. **The owners change** the holder's details and the name servers, turn the lock on and off, and get the code to move away. It is locked to begin with. Whatever could take a domain from somebody needs a passkey used just before, and all owners get an email. If a signed domain is to lead elsewhere, its key is taken from the registry first, and Innkeeper waits until everybody has forgotten it. (While building it: that is two days after the key was taken away. Whoever changes their mind meanwhile gets the key back. If the registry refuses the new name servers, the domain stays where it was, and the owners read why. The key also follows what somebody does with the DNS itself: if they turn the signatures off, or remove the DNS, Innkeeper takes the key from the registry. A new holder agrees to the registrar's agreement like the first one. If the holder is what the registry does not like before a domain is registered, the customer can put that right themselves.)
22. **Holders have to confirm who they are.** The registrar writes to them, and the domain stops working if they do nothing. The panel says so until it is done, with the last day, and can have the email sent again. The staff see whose is still open.

### Renewing

23. **What is paid is renewed** (Q2). Each hour, Innkeeper compares until when a domain is paid with the day by which the registrar has to know. If it is paid for longer, it renews it, and looks afterwards whether it is. The registrar's own renewing is off, so nobody pays for a domain that somebody ended. (While building it: Openprovider renews some domains only in their last 28 days. Then it is asked again each day. The two days are never the same: a contract begins with the order, and the registrar may want to know weeks before the registry does. So a domain is paid if that is for two months more than the registrar's day. The end from which it is renewed is written down before the registrar is asked, and no end is asked for again after a yes. If the registrar still shows the old end a day later, the staff hear of it.)
24. **The bill comes 30 days before that day**, and is to be paid 10 days before it, and not on the last one. If it is not paid on the last day but one, Innkeeper renews it all the same if the customer owes nothing else (Q3), and the bill goes the way of all late ones. A forgotten transfer must not take somebody's site and mail down. (While building it: the last day but one is 48 hours before the end. A bill for the year before that is still open counts as something else that they owe. The staff can have a domain renewed whoever pays, in its last two months. A bill that comes late gives a week at least. The reminder stays at 45 days, as California and New York want it no earlier, and comes a week before the bill at least.)
25. **If a domain runs out**, because somebody ended it or did not pay, its owners hear of it from us about a month before, about a week before, and within five days after, whatever the registrar sends. As long as the registry allows, they can have it back in the panel: first at the price of a year, and later at the higher one. Each has its last day beside it. (While building it:
    - A domain that ran out has a state of its own. Innkeeper writes it down once the registrar says so, or a day after the end if the registrar goes on listing it as before: some see to that at night. It looks at such a domain every six hours.
    - **A bill that is open is the simplest way back**: whoever pays it in the first days has the domain back within the hour. Once that costs more than a year, the contract of what nobody paid ends by itself, without a debt.
    - **Who had paid gets it back by itself** as long as that costs a year. If it costs more by then, because the registrar did not answer for days, one of the staff decides: it is the host's money, and the host's fault or the registrar's.
    - The year at the registry begins when the domain ran out. So a new contract's first period goes up to the registry's day, at the price of a year. The host's price for getting it back stands on the first bill as a line of its own, and never on a later one.
    - Openprovider changes the name servers of a domain that ran out. When it is back, it gets those that it had, and the key of its DNS again.
    - OpenSRS says neither until when a domain costs only a year, nor until when it can be had back at all. It shows it for as long as the first, so that is what Innkeeper goes by. 90 days after its end, a domain that is not shown is given up. No registry that we know keeps one for longer.
    - Our emails are about a month before, about a week before, and within a day after. The first is only for contracts that end: whoever has not paid has got the bill at that time.)
26. **Each night, Innkeeper asks the registrar** for all domains: until when, whether they are still there, whether they are locked. What differs from what it knows is shown to the staff. (While building it: with the lists of the registrars, and not one domain after the other, which would be thousands of calls. What is missing there, or unlocked, is then looked at by itself.)

### Those that are there already

27. **"In your account, and not in Innkeeper"** is a list on the staff's page. Each can be given to a customer, with a price, and is paid until the day on which it runs out. That is how a host brings those that they have, and how one is found again that was registered after the last backup. (While building it:
    - Innkeeper finds them in the lists that it reads each night anyway, and the staff can have it look at once. The host's own domains are marked as such, and stand aside.
    - If the name is in the projects of one customer already, the form proposes them. If it is in a project of somebody else, or of the host's, it cannot be given before that is settled: the name would answer for two.
    - The contract begins as paid until the registrar's day, at one of the ending's prices or at another one that was agreed. The first bill is for the year after. Bills for the time before are the host's to write, or were written elsewhere.
    - The registrar says whose a domain is, and since when. Many are older than what registries want today, so nothing of the holder is checked before somebody changes it.
    - It was theirs before, so it never goes back to its registry, like one that moved here. It is locked, as all are.)

### Moving

28. **Here**: the name and the code from where it is now, in the shop or in the panel. Before anything moves, Innkeeper [reads the records](0036-dns.md) that the domain has, and offers to take them along, so that the site and the mail go on. The page says at each moment what it waits for, and for how long. If it fails, the money goes back. (While building it:
    - **In the panel only.** To take its records along, a domain needs a project, and strangers have none yet. They order the hosting for a domain that they have, and move it later.
    - **Its DNS is here before it is**, with the records that it had, also those that lead visitors to its present server. The registry may give it our name servers hours before Innkeeper hears of that. Once it has arrived, the site here takes over from the old one in one step, and mail stays with whoever has it.
    - It can also go on leading where it leads. It has to if its registry has a key of its DNS (DNSSEC), until its present provider has turned that off: with our name servers, nobody would find it.
    - **What goes wrong is mostly the customer's to mend**: the code, a lock, or a present provider who says no. So they hear of it, and not the staff. They can try as often as they like for 30 days, or leave it where it is. Then the order ends, and the money goes back.
    - A move adds a year to what is left. So the contract is billed up to the registry's new day, and nobody pays twice for the rest of the old year.
    - **It was theirs before, so it stays theirs.** If they withdraw, it does not go back to the registry, like a new one. It stays registered to its end, without being renewed, and they can move it on. It costs the host a year at the registrar. Nobody gets the code of one that was paid with a stolen card.
    - One that leads here already, and whose DNS here is not this customer's, stays outside of their projects until it has moved: only the code shows whose it is.
    - The code is kept sealed, and erased once the domain is here or the order is over.)
29. **Away**: unlock, get the code, done. Nobody asks why, and it costs nothing. Where ICANN lets the old registrar refuse, in the first 60 days, the page says until when. Once it has left, its contract ends, and nothing more is billed. (While building it: the registrar *may* refuse in that time, and the policy does not say that it has to. ICANN's council decided in 2025 on [other times](https://domainincite.com/?p=30891), 30 days for all, and nothing after a change of the holder. We found no day from which they hold. Innkeeper writes the email to the owners before it gets the code, so nobody has a code of which they do not hear. After that, it looks each hour whether the domain is gone, for ten days, and four times a day for two months. The rest of the year moves along with the domain, so nothing of it comes back. A bill for the next year does. A domain that is gone without anybody having had the code is no move: the staff look at it.)

### Leaving it

30. **A domain that somebody ends** stays until the day until which it is paid, and then runs out. The page says that anybody can take it afterwards, and that moving it away is how one keeps it. (While building it: the pages where one ends something without a sign-in look for words, and a name can be that of a domain and of a site in the hosting. If somebody writes little more than "domain tulips.com", it is the domain. If it is not clear, nothing ends, and the staff decide.)
31. **Consumers who withdraw** within 14 days pay for the days that they had it (Q4), as for hosting. The domain goes back to the registry, or with them to another registrar, if they get the code first. What the host paid for it is lost as a rule. (While building it:
    - The domain and the hosting are two contracts, and each can be withdrawn from alone. Whoever names the order on the page without a sign-in withdraws from both.
    - The domain goes back **a day after** the withdrawal, and not at once: it cannot be undone, and one person of several may have done it. Whoever gets the code in that day keeps the domain registered until it has moved.
    - Some registries take a domain back in the first days only, or never. Then it stays registered to its day. Nobody pays for that, and nobody renews it.
    - **Getting a domain back has a price of its own, and is done at once.** So that price is not given back once the domain is there. The order page says so in the sentence that they tick. We think that this is what the law means by services that are done in full, and a lawyer should look at it.
    - A domain that was paid with a stolen card goes back at once, and nobody gets its code.)

## Questions for the owner (decided as recommended, 2026-12-27)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **Is the first year cheaper?** | (a) No, each year costs the same, and a voucher can make the first one cheaper. (b) Two prices for each ending. | **(a)**. A low first price with a high second one is what people like least about buying domains. Whoever wants it has the voucher, and the page says the later price in the same sentence. |
| Q2 | **Who renews?** | (a) Innkeeper, what is paid. (b) The registrar, by itself, and Innkeeper turns that off for what somebody ended. | **(a)**. With (b), a mistake costs the host money for each domain, and what is renewed cannot be undone. With (a), a mistake could cost a domain. So the bill comes early, the staff hear of each domain that is not renewed ten days before its last one, and most endings can be had back for a while. |
| Q3 | **And if the bill is not paid in time?** | (a) Innkeeper renews it all the same for those who owe nothing else. (b) The domain runs out. | **(a)**, and the host can turn it off. It risks the price of a year, for a customer whose contract goes on. With (b), a transfer that somebody forgot takes their site and all their mail down. |
| Q4 | **What does a consumer pay who withdraws?** | (a) The days that they had it. (b) The whole year. | **(a)**. Whether (b) would hold before a court, nobody has decided, and it is about few people and some euros each. |
| Q5 | **Which endings at first?** | (a) All of three letters and more that ask nothing special, and `.de`, `.eu`, `.at`, `.ch`, `.nl`, `.be`, `.us`, `.io`, `.co` and `.me`, as far as the registrar has them. (b) All that the registrar has. | **(a)**. `.uk` comes after 11 May 2027, when it works like all others. `.de` is sold through Openprovider alone, as OpenSRS does not let it end like the others. Each further one is a small step. |
| Q6 | **Can strangers buy a domain without hosting?** | (a) No. (b) Yes. | **(a)** to begin with. A name alone, for ten euros and with a stolen card, is what those want who send false mail. A customer can have as many as they like. |

## How

- `internal/registrar` has the interface, and the two rules. `internal/registrar/openprovider` and `internal/registrar/opensrs` know the few calls that Innkeeper needs, and each has a made-up registrar beside it for the tests, which answers as the reference says. The scenarios can be run against the accounts for trying out, too.
- Prices come as decimal numbers, and become amounts without floating point ([ADR-0045](0045-products-prices-and-the-seller.md)).
- `products` get the kind `domain`, and `domain_endings` what an ending has besides: the registrar, what it charges, and what it costs to get a domain back.
- `domains` has one row for each: the name, the customer, the subscription, the project with its zone, the registrar, the dates, and what it waits for. A loop looks at what is due, as for sites and bills.
- `internal/domains` has all of it, with the contract `innkeeper.domain.v1`. Billing learns that a subscription can have a day of its own by which it has to be paid.
- A trial of the first real domain is a step of the exit check of P3, with the owner's account.

## Pull requests

1. This design.
2. **The registrars**: the interface, both clients, the made-up ones, and connecting an account.
3. **Endings and their prices**, with the rule and the list.
4. **A domain for a customer**: finding one, ordering it, the holder, registering, its DNS and its key. First what the control plane does, and then its pages in the panel and the console.
5. **In the shop**, with the hosting.
6. **Having one**: the page *Domains*, name servers, the holder and their proof, the lock, moving away.
7. **Renewing**, running out, getting back, ending, withdrawing.
8. **Moving here.**
9. **Those that are there already**, and after a backup.
10. Threat note, guide, browser test, server checks.

## Not in this slice

- **Proposals for a name.** They come with the AI's help in the shop, in slice 12.
- **Names that cost more** (*premium*), and names of a new ending before it opens.
- **Hiding the holder** for a price. The registries show little of private people since 2018, and ICANN's rules ask nobody to.
- **Forwarding of email**, as mailboxes have it already, and of the domain, which sites do.
- **More registrars**, and hosts who are one themselves. The interface is meant for that.
- **Domains of firms by the thousand**: changing many at once comes with bulk actions in P4.

## Consequences

- A site can begin with its own name, without a second shop and without records to copy.
- A host needs an account with money in it at a registrar. If it is empty, nothing is renewed. That is why Innkeeper looks ahead by 30 days.
- A domain is the first thing we sell that we cannot make ourselves, and cannot give back. So more can go wrong between two programs than before, and most of the code is about that.
- The rules change, and differ by country. The list of endings is short on purpose.

## Alternatives considered

- **A library that speaks to many registrars.** There is none in Go that is looked after and knows these two. What we need are some fifteen calls each.
- **Being a registrar.** ICANN wants money, insurance and people for that.
- **The domain as an extra of the hosting.** It lives longer than a project, moves between them, and has a day of its own on which it ends.
- **Asking the registries whether a name is free**, by the DNS or their public lookup, instead of the registrar. It costs nothing, and [is wrong for some](https://centralnicregistry.com/support/information/rdap): a name can be kept back although nobody has it.
