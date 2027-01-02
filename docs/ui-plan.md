# UI · A new interface: the plan in slices

**Status**: accepted. The owner took the recommendations D1 to D9 on 2026-12-30, after choosing the direction from a [first design](https://claude.ai/artifact/WjJAayVombpUpargW7mPmF) of eight screens and a sheet of building pieces, in light and dark (private to the owner for now).

Innkeeper can do much by now, and shows all of it at the same time. Every page is a row of cards that look alike, and what is broken stands beside what is well. Whoever runs a business with it has a menu of 24 entries in one list, one of which opens 15 more. A customer with one website begins on a page about "projects". This phase gives every page the same calm look, and puts first what somebody came for.

> **Exit**: at least four of five people who have never run a website put one online, add a mailbox and bring back an older version of a page, without help, one of them on a phone. And a host settles all that waits for them from their first page.

The rules are those of the plans before: slices in order, each with its design first, its guide, and its checks. Seven are added:

- **The lamp is lit only where somebody is needed.** Yellow marks what waits for a person, and nothing else. Beside it stands the button that settles it.
- **Each page has one thing that it is about**, and one main button. The rest is there, and quieter.
- **Pictures and numbers before sentences.** A sentence is there for what neither can say.
- **Nothing gets lost.** What can be done today can be done afterwards, and every address goes on working.
- **Light and dark are drawn, not turned over.** Each page is looked at in both, on a computer and on a phone.
- **For everybody**: by keyboard, with a screen reader, without colours, without motion. On a phone, what one touches is 44 pixels high. The [rule](https://www.w3.org/WAI/WCAG22/Understanding/target-size-minimum.html) wants 24.
- **Not slower.** A project's page loads 421 kB of programs today, packed. It may not become more.

## What is there already

- **A design system** ([guide](design-system.md)): colours by what they are for, in both themes and with their contrast tested, and some 25 components with a catalogue. All pages use it, so much of the look changes in one place.
- **A look for each host** ([ADR-0067](adr/0067-several-names.md)): one colour, from which the others are worked out, and a logo.
- **Tests that click through everything** on real servers, on both systems.
- **The work itself**: some 60 addresses, 321 cards, 33 dialogs and 17 tables, in 88,000 lines. They use nearly all of the 713 things that Innkeeper can be asked for.

What the design shows, and what of it is there:

| In the design | Today | Slice |
|---|---|---|
| One list of what needs somebody | In parts. The staff look in five places: alerts, advice, tickets, orders that wait, bills not paid. Customers see notices on several pages | 3 |
| *Full in about nine days* | An alert at 90% | 3 |
| *Your card runs out* | The month is known. Nobody says it | 3 |
| A picture of each site | No | 4 |
| Page views | Requests of all kinds, for 90 days. A page with twenty pictures counts 21 | 4 |
| What happened lately, for customers | The log is for the staff only | 4 |
| Find or do | A field in some lists, each for itself | 5 |
| A site with two questions | It takes several forms, on several pages | 6 |
| Trouble beside the ticket | Yes. To put it right from there: no | 8 |
| Updates that are tried on a copy | No. It is slice 2 of [P6](p6-plan.md#2-updates-that-are-tried-first-m) | – |

## Decisions

| # | Question | Decided as recommended |
|---|---|---|
| D1 | **When is it built?** (a) Now, on top of P4, before P6 and the rest of P5. (b) Once P2 to P4 are in `main`. | **(a)**. It needs no server, no host and no lawyer, so it does not stand still while we look for them. And P6 brings many new pages, which are then built once. The price: some 40 more pull requests on a pile of more than 250. If the review of P2 changes a page, the change has to be carried up through pages that look different by then. |
| D2 | **In which release does it come?** (a) In `v0.4`. `v0.1.0` goes out as it is. (b) In a release of its own, `v0.5`, and P6 and P5 move on by one. | **(a)**. `v0.4.0` [waits for hosts](STATUS.md#what-v040-waits-for) anyway. Those who bring their business then see the new interface first, and no other number changes. If the hosts are faster than we are, `v0.4.0` goes out without it. The pre-releases `v0.4.0-alpha.N` get it slice by slice. |
| D3 | **All pages at once, or old and new side by side?** (a) The look of everything changes with the first slice, and then the pages, one area after the other. (b) A button with which people go between the old interface and the new one. | **(a)**. Two interfaces are two to mend and to test. Nobody uses the old one yet. |
| D4 | **How deep does it go?** (a) About 25 screens are drawn, and built as drawn. The others get the frame, the pieces and one of three patterns: a list, one thing, a form. (b) Every screen is drawn. | **(a)**. A page such as *Books* or *Audit log* is opened once a month. What it needs is order, not a drawing. Before each slice, its screens come onto the canvas, and you look at them first. *On 2027-01-01, the owner asked for slices 8 to 12 to be drawn and then built, without waiting for that look: the drawings are on the canvas all the same, and what does not please is changed afterwards.* |
| D5 | **Only the look, or also what the design promises?** (a) Also the one list, the search, page views, pictures of sites, and the forecast for disks. (b) The look alone. | **(a)**. The list and the search are what makes it easier. A new colour on the same 24 entries does not. |
| D6 | **Where do the pictures of sites come from?** (a) The person's own browser shows the site small, and locked so that nothing in it runs. If a site forbids that, there is the picture that it names for sharing, or else its icon on its colour. (b) A browser on the server takes a picture each night. (c) No pictures. | **(a)**, for up to six sites on a page, once their domain leads here. [About 30% of all sites](https://almanac.httparchive.org/en/2025/security) forbid it, and [48% name a picture for sharing](https://almanac.httparchive.org/en/2024/structured-data). [We tried it](#a-site-shown-small). With (b), a large program opens the pages of strangers on the server that has everybody's data. |
| D7 | **Whose colours does a customer see?** (a) The host's, as now. The lamp stays yellow for everyone. (b) The lamp takes the host's colour as well. | **(a)**. Yellow is a sign here, like the red of what deletes. A sign has to mean the same everywhere. |
| D8 | **Do people try it before we call it done?** (a) Yes: five who have never run a website, and two who run servers, for half an hour each. Once after slice 6, and once at the end with others. You find them, and I write what they are asked to do and what we note down. (b) Only our own tests. | **(a)**. [Five people find about 85%](https://www.nngroup.com/articles/why-you-only-need-to-test-with-5-users/) of what is hard to use. Our tests know where to click, so they find none of it. |
| D9 | **Other languages.** The shop, bills and letters are in English and German. (a) The panel stays in English until P7, as planned. (b) German now. | **(a)**. This phase makes most texts shorter. Whoever translates before that translates twice. If a host in Germany comes first, German for the customers' pages is a slice of its own right after this phase. |

### A site shown small

Tried for this plan on 2026-12-30, in Chromium on one machine, with three made-up sites in frames that allow nothing (`sandbox=""`):

| | What happened |
|---|---|
| A site that says nothing about frames | It is shown, 1,280 pixels wide and made small. Its script did not run, and could not lead away from the panel |
| Two that forbid it, one with each of the usual headers | An empty frame. So the server has to know beforehand, from the answer that it gets when it checks the site |
| How the request looks | The browser says that it is for a frame. So the panel's own looks need not count as page views |

Not tried: real sites, other browsers, and many sites at once.

## The slices

Sizes as before: **S** is about one pull request, **M** two or three, **L** four or more.

### 1. The pieces (M)

- **First we count.** The browser test does ten things that people do often, such as *add a mailbox* or *answer a ticket*, and notes the clicks and pages on the way, as it is today. The end of the phase is measured against that: none may take more, and most have to take less.
- Colours, sizes, corners and shadows as designed, in both themes. A role of its own for the lamp. A host's own colour goes through the same rules anew.
- New pieces: the head of a page, what needs you, a number with its story, a picture of a site, the door for people and firms, tiles to choose from, and lists for much and for little. Lists of the staff stay dense.
- **Pictures of the core pages in the checks**, in both themes, on a computer and a phone. A change that nobody meant shows there. The [development plan](02-development-plan.md#102-practices) has wanted that since the beginning.
- A small program that lists what the pages can ask Innkeeper for. After each slice, nothing may be missing from it.

*After this slice, every page has the new colours and pieces, and still its old order.*

### 2. The frame (M)

- **The menu in groups, with icons.** For the host: *Customers*, *Money*, *Support*, *Servers*, and settings at the end. The 15 parts of *Sales* go where one looks for them.
- **For customers, the menu of their project**: *Home, Sites, Email, Domains, Files, Backups…*, and below it their account. Whoever has several changes between them at the top. Whoever has one never reads the word.
- At the bottom on a phone, with the five that matter most.
- Who may see what stays as it is, and so do all addresses.

### 3. What needs you (L)

- **One list for each person**, made on the server: what waits, since when, and where it is settled. For the staff from alerts, advice, tickets, orders, late bills, renewals that failed, and moves. For customers from their bills, cards, answers, updates, sites and space.
- It has what is worth a click today. *Remind me tomorrow* puts a thing away, for that person alone. What is grave comes back sooner.
- **Before it happens**: when a disk will be full, from how it grew in two weeks, and when a card runs out.
- The numbers in the menu come from the same list, so they never say something else.

### 4. The customer's first pages (L)

- **Home**: what needs you, the sites with their pictures, room in the plan, the nights that are safe, what happened lately.
- **One site**: updates, page views, address and certificate, fast pages, the way back to an earlier day. Then what else can be done, as tiles, and last its settings.
- **Page views**, counted by the edge without cookies and without a word about who came. Robots that say so are left out.
- **What happened lately**, from the log: what concerns the project, in plain words.

### 5. Find or do (M)

- **Ctrl K, or the field at the top**: sites, domains, mailboxes, customers, bills, tickets, servers, pages of the panel and of the help. And things to do: whoever types *mail* finds *Add a mailbox*.
- It finds only what that person may see. This is checked on the server, and gets a threat note.
- It answers while one types, also with 2,000 customers.

### 6. Adding something (M)

- **A site with two questions**: what it shall be, and where people find it. Then one sees it being made, and at the end the door is lit.
- In the same way a mailbox, a domain, a database and an app. What a form can work out by itself, it does not ask. The rest is under *More*.
- *One from elsewhere* leads to [bringing a site](adr/0066-bringing-ones-own-site.md), which is there already.

*After this slice, the first five people try it (D8): [what they are asked](trying-the-interface.md).*

### 7. The rest of the customer's pages (L)

- Email, domains and DNS, files, backups, databases, apps, security, people, bills, products, help, and one's own account.

### 8. The host's day (L)

- **The overview**: what needs you, four numbers, servers, income by month, and who is new.
- **Tickets**: the list, the conversation, and what is known about the customer beside it. What Innkeeper found stands above the answer. Whoever may put a site right can do it from there.
- **Customers**: a list, and a page for each with everything on it, from their sites to their bills, and room for a note.

### 9. The host's money (L)

- Orders, bills, payments and what is late. Products and prices, the shop, domains, taxes, books and numbers. *A bill* and *a product* are drawn; the others follow the patterns.
- Resellers and several firms: whose sales one looks at is said once, at the top.

### 10. The host's servers (L)

- Servers, advice, Guard, updates, jobs and the log. Moves from cPanel and WHMCS. Staff, brands, programs and settings, with a search of its own. And the setup, which is the first that anybody sees of Innkeeper.

### 11. Before the panel (M)

- The shop, the order and the payment, signing in, invitations, the status page, and the look of the emails. A host's customers see these first, in the host's colours.
- Words that the law wants stay where they are and as they are.

### 12. Tried by people, and the exit check (M)

- Five others, and two who run servers (D8). What stops them is mended, and tried by somebody else.
- The ten things of slice 1, counted again. Every page once by keyboard and once with a screen reader. Each guide says what the pages say now.

*After this slice, the exit of this phase is reached.*

**What is there without people**, since 2027-01-01:

| | Before | Now |
|---|---|---|
| The ten things, all together | 38 clicks, 11 fields, 20 pages | 24 clicks, 8 fields, 15 pages. Seven take less, and none takes more |
| Every page by keyboard | | The Tab key goes to everything on all 166, and one sees where one is. CI checks it |
| Every page with a screen reader | | Read by Orca, with Chromium on Linux. It said words as one at some 230 places, such as "WordPress7.0", and no page had a title of its own. Both are mended, and CI checks both |
| One main button on a page | | Two pages had two, and one said the same as the lamp. CI checks it |
| The guides | | Each path and each button that they name is there. A test reads them |

The pages before the panel have one button for each plan, as drawn. Nobody who needs a screen reader has tried the pages yet, and nobody has listened to them with NVDA or VoiceOver. Both belong to the trials.

**What waits for people**: the five ([what to ask them](trying-the-interface.md)), twice, and the two who run servers.

## What this changed in the development plan

| Before | Now |
|---|---|
| No phase for the interface | This one, after P4 and before P6. Two months, as a guess: the others have eleven to fourteen slices and three months each, and this one needs no servers |
| [§8.4](02-development-plan.md#84-design-process): people try each phase, five to eight of each kind | Seven people, twice, and the pilot hosts besides |
| Search across everything, somewhere before 1.0 | Slice 5 |
| Comparing pictures of core pages in the checks | Slice 1 |

## What comes later

| What | When |
|---|---|
| Innkeeper as an app on the phone, with messages about alerts and tickets | Once somebody asks. The pages work on a phone before that |
| An order of one's own for the first page | Once somebody asks. A good order for all comes first |
| More than the colour and the logo of a host | [As decided](adr/0067-several-names.md) in P4, not at first |
| German and other languages in the panel (D9) | P7, or earlier for a host |
| A check of accessibility by people from outside | P7, as planned |

## Risks

- **The pile** grows (D1). What helps is what helped before: `v0.1.0`, and then P2 to P4 in their order.
- **Something gets lost on the way.** Nearly 90,000 lines change their place. So there is the list of what the pages can ask for, and the tests that click through everything come along slice by slice. None is dropped because it is in the way.
- **The tests cost more than the pages.** They find buttons and fields by their words, at some 2,700 places. Where a word is good, it stays.
- **Pretty, and slower to use.** Whoever has 2,000 customers wants forty lines on a screen, not six tiles. The two who run servers are asked for just that.
- **Taste.** You look at each drawing before it is built, since a drawing is changed in minutes and a page in hours.
- **Review time** stays the pace-setter. Here a look at the pictures says much of what the code does.
