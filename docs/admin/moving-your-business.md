# Move your business here

You host sites with cPanel, and send your bills with WHMCS. This guide is the way of both to Innkeeper, from the first look to the day on which you switch the old servers off. It puts the other guides in order, and says when each is due.

It takes about six weeks, and most of that is waiting and looking. What your customers notice of it is this: their site says *One moment* for a minute or two, on a night that you choose. And they get a letter with a new way in.

> **Nobody has gone this way with a real business yet.** We have gone it with [a made-up host](../testing.md#the-exit-check-of-p4) of two hundred accounts and their clients, on both systems that Innkeeper runs on. We may not run cPanel or WHMCS ourselves ([why](../p4-plan.md#we-must-not-use-cpanel-or-whmcs-to-build-this)). So go slowly, look at each step, and keep what you have until all is well. If you want to be among the first, [tell us](../alpha.md#tell-us) before you begin. Everybody can read that, so name no customer of yours there.

**You only have cPanel?** Then leave out all that is about WHMCS. **You want to keep WHMCS?** Then bring the accounts as here, and [have WHMCS sell what runs here](whmcs.md) instead of the day in step 5.

## The way at a glance

| When | What | What your customers notice |
|---|---|---|
| **A month before** | [Get the new server ready](#1-a-month-before-the-new-server), and [try out what would become of everything](#2-a-month-before-the-try) | Nothing |
| **A week before** | [Bring all accounts here](#3-a-week-before-the-accounts-come), and look at them. They stay closed, and get what is new each night | Nothing |
| **The night** | [Switch the accounts over](#4-the-night-the-switch) | *One moment*, for a minute or two |
| **The morning after** | [WHMCS stops, and the clients come](#5-the-morning-after-the-clients-come) | A letter, and a new way in |
| **The weeks after** | [The first bills, the last DNS records](#6-the-weeks-after), and then the old servers are switched off | Those whose DNS is elsewhere change two records |

**The accounts come first, and the clients after them**: a client only comes once their site is here. **Keep the time between short**, best one night. In that time, WHMCS does not know that the sites have moved. An order there makes an account on the old server, where nobody needs it. A site that it suspends there goes on here. And your customers have no way in: what they change in cPanel, nobody sees any more.

If your accounts are on several servers, bring one after the other, and leave WHMCS once the last is here. Meanwhile, [WHMCS can look after those that are here already](whmcs.md#accounts-that-came-from-cpanel).

## 1. A month before: the new server

1. **Install Innkeeper** on a [server of its own](first-server.md). It needs room for all accounts, and for their [backups](backups.md) if you keep them there. Give it [its names, its name servers and the name that leads back](first-customer.md#2-give-the-server-its-names), and ask whether port 25 is open.
2. **If your name servers have names of your own**, such as `ns1.host.example`, keep these names. [Enter them here](domains.md) now. On the day, only their addresses change, and no customer has to do anything.
3. **Choose a place for [backups](backups.md)**, and keep the [recovery kit](recovery.md).
4. **Enter an [email relay](setup-and-settings.md#email-relay)** for the letters to your customers. New servers are distrusted for weeks, and you do not want your first letter to be spam.
5. **[Say who sells](first-sale.md)**, with your address and your taxes. Connect [the same account at Stripe](cards.md) as in WHMCS, or cards cannot come along. Connect [your account at the registrar](selling-domains.md), and give each ending that you sell a price.
6. **Set your [shop](shop.md) up**, and leave it closed. You will need it on the day, as WHMCS takes no more orders from then on.

## 2. A month before: the try

**Begin with one account that is yours**, or that of a friend. [Connect the old server](moving-a-server.md#1-connect-the-old-server), say what its packages become, and bring this one. Go all the way with it, up to [the switch](moving-a-server.md#6-switch-over) and [back](moving-a-server.md#go-back). Now you know how it feels, and how long it takes.

**Read what the list says of the others.** *To decide* is what waits for you: a domain that is here already, or a name that somebody has. *Good to know* tells you who uses a version of PHP that is not here. There is time to write to these.

**Then see what would become of your clients.** Upload a dump of WHMCS's database, and read [how far you can believe it](leaving-whmcs.md#3-how-far-can-you-believe-it), and [the sums](leaving-whmcs.md#4-the-money). This changes nothing, neither here nor there. Decide [what is open](leaving-whmcs.md#5-decide-what-is-open): your answers are kept, and hold for every later dump. That *its account is not here yet* is said of nearly all of them for now.

**If the sums do not agree, stop here**, and [tell us](#tell-us-how-it-went). Everything until now can be repeated as often as you like.

## 3. A week before: the accounts come

1. **[Bring all accounts](moving-a-server.md#3-choose-accounts-and-bring-them).** They are packed two at a time, with the lowest priority, so you can do it during the day. How long it takes depends on how much they have, and on the old server's disks and network. The page says how far it is.
2. **Turn on *Each night*, under *How they come***. From then on, what is here is never older than a day.
3. **Look at those that *need you***: something is worse here than over there. Innkeeper has [compared](moving-a-server.md#4-look-at-them) each site with the one over there. Mend it, or say that it is good enough.
4. **Open the ten sites that matter most to you**, and try what is behind a sign-in: a shop up to the till, and a form.
5. **Read [what each account needs](moving-here.md#4-read-what-came-of-it)** that did not come as it was.

Tell your customers that you will be working on the servers in that night, and that they should not change anything in cPanel until they hear from you.

## 4. The night: the switch

**A day before**, choose all accounts and then **[Get ready](moving-a-server.md#a-day-before-get-ready)**. Others then remember your DNS records for five minutes instead of hours.

**Upload a new dump of WHMCS**, and look whether something new is to be decided. Now that the accounts are here, their clients find them.

**In the evening**, switch over one account that you know, and open it. Then choose all others, and **[Switch … over](moving-a-server.md#switch-over)**: at once, or at a time in the night. As many go at the same time as you have set under *How many at once*. **With five, it is about five accounts a minute** if little has changed, so forty minutes for two hundred. Each visitor reads *One moment* for half a minute to a minute of that. After three in a row that did not work, the others wait for you.

**In the end**, the list says of each that it is live. Look at those that are not, and at a dozen that are. [Suspended ones](moving-a-server.md#suspended-accounts) go with the others, and stay closed. Each site is also reached by those whose provider still remembers the old address: the old server leads them here.

**If your name servers have names of your own**, change their addresses at your registrar now.

> **Until when can I go back?** For each account, as long as the old server is there: **[Go back](moving-a-server.md#go-back)**. But what people have written here since then stays here. So decide it in the same night, and not after a week.

## 5. The morning after: the clients come

This is [a day of its own](leaving-whmcs.md#6-the-day-of-the-move), and most of it is looking.

1. **Stop WHMCS**: its job, and orders and payments with the maintenance mode.
2. **Upload the last dump.** Innkeeper takes only one from after that.
3. **[Bring one client](leaving-whmcs.md#7-who-comes)** whom you know, and compare everything on their page with WHMCS. Then ten, and then all. What each owes, has and pays is what WHMCS said, or they do not come.
4. **[Ask for their cards](leaving-whmcs.md#8-their-cards).**
5. **Give the accounts of your resellers' customers to them.** WHMCS does not know these accounts, as it only knows the reseller. On the old server's page, choose under **Resellers over there** who each of them is here. They need a product with [a plan for resellers](resellers.md).
6. **[Write to your customers](leaving-whmcs.md#10-write-to-your-customers)**, first to one, then to all. Be there on that day, and on the next: *there are no passwords any more* is what they will ask about.
7. **Open your shop.**

> **Until when can I go back?** For each client, [as long as nothing has happened here](leaving-whmcs.md#if-somebody-has-to-go-back): no bill, no payment, no ticket. So bring one, look, and only then go on. Once all are here and have been billed, there is no way back.

## 6. The weeks after

- **[The first bills](leaving-whmcs.md#9-the-first-bills)**: look at what will be billed next, and then let Innkeeper write the bills. It writes none before you say so, unless you have sold here before.
- **Those whose DNS is somewhere else** have to change it themselves. The old server's page counts them under **Who still needs this server**, and writes to them. A second letter goes out by itself after a week.
- **[The old addresses of WHMCS](leaving-whmcs.md#11-the-old-addresses-and-the-old-whmcs)** can lead to your panel.
- **Those who have not come in yet** get a second letter from you.
- **[Tell us how it went](#tell-us-how-it-went).** Do that before the next point.
- **[Switch the old servers off](moving-a-server.md#7-switch-the-old-server-off)** when nobody needs them any more, some weeks later. Keep a backup of each. **Keep WHMCS** for as long as you have to keep your books: the old papers and tickets are there.

## If something does not work

| What | What to do |
|---|---|
| Something has to be decided about an account | [Decide what is open](moving-here.md#2-look-into-it). The next ones go on meanwhile |
| A site is *Worse here* | Open both next to each other. Often, it is a version of PHP, or an address that is written into the site. Until it is right, it stays with the old server, and you switch it over another night |
| The switch did not work, and the old site is back | Nothing is lost. The page says why. Try it again the next night |
| Three in a row did not work | It is something with the servers: the old one is away, or this one has no room. The page of the old server says what |
| A client does not come | The list says why. WHMCS has written nothing since it was stopped, so there is time, but look first whether a domain of theirs ends soon |
| Somebody does not find their way in | The link in the letter works once, for 14 days. Whoever has been in already chooses **Lost your passkeys?** on the sign-in page. To all others, [write again](leaving-whmcs.md#10-write-to-your-customers), from three days after the first letter |

## Tell us how it went

Whether this works with a real business, only you can find out. On the page of the old server, and on that of WHMCS, **How it went, without names** writes a short text about it ([more](moving-a-server.md#tell-us-how-it-went)). Nothing is sent by itself. If you read it and send it to whoever asked you for it, the next host has it easier.
