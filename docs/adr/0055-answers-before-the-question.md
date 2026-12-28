# 0055. Answers before the question

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P3 on 2026-12-26
- **Date**: 2026-12-28

## Context

The [support desk](0054-the-support-desk.md) answers whoever asks. This slice of [P3](../p3-plan.md#11-answers-before-the-question-m) is for those who then need not ask:

- **Help pages** with what many ask, which show up while somebody writes a ticket;
- **News** of the host's, such as a new version of PHP or a holiday;
- a **status page** that says whether all is well, and that is still there when the server is not.

### What others do

- **WHMCS** has a knowledge base, announcements and *Network Issues*, all on the server that they are about. When that is away, so are they.
- **Programs for support** show fitting pages while somebody writes, as [Document360](https://docs.document360.com/docs/ticket-deflectors) and Zendesk do. How much that saves, only those say who sell it. We found no study by a host. So we count it ourselves, and promise nothing.
- **Status pages** come from firms that sell just that, or from small programs that write static files, such as cState and Upptime. The advice is the same nearly everywhere: [not on the servers that it is about](https://www.statuspal.io/blog/2021-04-09-learning-from-facebook-keep-your-status-page-separately-from-your-infrastructure).

### Where a page can live when the server is away

A small host has one server. The page then has to be with somebody else, for as good as nothing, without another program to look after. What nearly every host has or can have in ten minutes is a **bucket**, the kind of storage that [backups](0028-backups.md) go to already. Each file in a public one has an address with HTTPS. What we found:

| | Address of its own, with HTTPS | What a file each minute costs |
|---|---|---|
| [Hetzner](https://docs.hetzner.com/storage/object-storage/faq/general/) | `https://BUCKET.fsn1.your-objectstorage.com/FILE`. [No domain of one's own](https://docs.hetzner.com/storage/object-storage/supported-actions), and no page for `/` | Nothing besides the monthly price: writing is free |
| [Backblaze B2](https://www.backblaze.com/cloud-storage/transaction-pricing) | [An address of theirs](https://www.backblaze.com/docs/cloud-storage-deliver-public-backblaze-b2-content-through-cloudflare-cdn) | Nothing: writing and reading are free |
| [Cloudflare R2](https://developers.cloudflare.com/r2/buckets/public-buckets/) | With a domain of one's own that is at Cloudflare. The address without one is not meant for real use | Nothing: about 45,000 writes a month, and [a million](https://developers.cloudflare.com/r2/pricing/) are free |
| [Amazon S3](https://docs.aws.amazon.com/AmazonS3/latest/userguide/WebsiteEndpoints.html) | An address of theirs for the file. As a website, it has no HTTPS | About 25 cents a month, at [half a cent](https://upstash.com/blog/aws-s3-pricing-explained-2026) for each thousand |

Hetzner says that this kind of storage is not made for thousands of visitors at once. A status page of a small host has a few hundred on its worst day, and two small files for each.

### What may be sent by email

Emails that a contract needs may go out without anybody's consent. [Two guides](https://publicare.de/en/blog/promotional-email-sending-14-common-myths) for senders in Germany have a message about an update of a product they bought as an example. [As soon as there is advertising in it](https://certified-senders.org/email-directive/2-permission/), it needs consent like a newsletter, with proof, and a way out in each email. Neither names hosting. So Innkeeper sends what concerns somebody's own server, and no newsletters.

## Decision

### Help pages

1. **A page has a title, a text, a language and a subject**, such as *Email*. The staff write it in the console, see it as visitors do, and publish it. Texts have the few marks that [answers of the assistant](0042-ai-for-the-one-who-runs-the-server.md) and the shop's texts have, and links and pictures in addition. Everything is shown as text by our own code: no page can run anything.
2. **They are public** (Q1), at `/store/help`, with a search. A page can be for signed-in customers only. They are there also if there is no shop.
3. **Innkeeper brings twelve** in English and German, about what is the same for each host: setting up a mail program, moving a site here, a domain that does not lead here yet, a site that shows an error, bills. They speak of the panel as it is. A host takes over what they like, changes it, and publishes it. Nothing is public by itself.
4. **The search** is PostgreSQL's, which knows the words of both languages, with the title before the text. Nobody writes down what people look for.
5. **While somebody writes a ticket**, up to three fitting pages stand under the subject. They open beside what was written. Nothing stands in the way of asking all the same.
6. **Did this page help?** *Yes* and *No* are counted, without who said so. The staff see for each page how often it was read, and what people said.
7. **From a ticket to a page.** The staff put a link to a page into an answer from a list. An answer of theirs that others need, too, becomes the draft of a page with a click. What the customer wrote is not in it.

### News

8. **News has a title, a text for each language, and from when to when it is shown**: to everybody, in the shop too; to customers; or to customers with a project on one server.
9. **In the panel**, what is new stands on the first page until somebody has read it, and all of it in a list. What is for everybody is at `/store/news`, and as a feed (Atom).
10. **By email only what concerns somebody's own server** (Q3), such as an hour in which it is away. The page asks the staff to confirm that there is no advertising in it. It goes to the customers' owners, like bills, and once.

### The status page

11. **It speaks as visitors do.** For each server, by a name that the host gives it for others, it says how *Websites*, *Email* and *Databases* are: works, has trouble, is away, or is being worked on. *The panel* and the *Name servers* are one for all. A host with one server can leave its name out.
12. **It knows by itself** (Q2). What Innkeeper's [monitoring](0029-monitoring-firewall-and-guard.md) finds wrong with a server or a service stands there after five minutes, and that it is over once it is. Only what concerns many is there: never one customer's site, a name, or how somebody attacks us.
13. **The staff say more.** They write what they know, and what they do. Each entry has its time. They can write one that Innkeeper did not find, and say of one that it is a false alarm, which takes it away. The page has what was in the last 90 days.
14. **Planned work** has a beginning, an end and a text. It stands there a week before, and goes to those customers by email whose projects are on that server. What fails meanwhile is part of it, and nobody gets an alert twice.
15. **In the panel**, whoever is concerned sees it on the first page and above the form for a ticket.

### When the server is away

16. **The page is two small files.** Innkeeper has them at `/status`, and puts them into a **bucket at another provider** that the host connects (Q4): the page when it changes, and how things are each minute. It writes with a key of its own, reads the file back as a stranger does, and says what is wrong if it cannot. That everybody can read the bucket is set on the provider's page, as each has another way for that. So backups never go into the same bucket: Innkeeper refuses both.
17. **It notices by itself that nobody writes any more.** The page asks for the second file each minute. If that is older than four minutes, it says in large letters since when nothing was heard from the server, and that the host knows, if the [watchdog](0029-monitoring-firewall-and-guard.md) is set. So the worst case needs neither a program elsewhere nor somebody awake.
18. **A word from the phone.** If the host puts a file `note.txt` into the bucket with their provider's own page, the status page shows it as text, while it hears nothing from the server. A note that is older than that is from the last time, and is not shown. The guide for recovery says so, and so does the recovery kit.
19. **Nothing comes from elsewhere**, no cookie is set, and nobody is counted. The page has its own rules for the browser, as a bucket sends none.
20. **Its address** stands in the panel, in the shop, on the page that a stopped site shows, and in emails about faults. It is the one of the bucket. If that is not right for an hour, the staff get an email, and links lead to the page on the server. It has a feed. Strangers cannot leave an address: the emails could not leave when it counts.

### Who may what

21. A new permission, *write for customers*, which owners, system administrators and support have. Connecting the bucket is a setting. The audit log has what was published, changed and taken away.
22. **In backups** is all of it. After a restore, the page says what is true by itself within minutes.

## Questions for the owner

| # | Question | Decided as recommended |
|---|---|---|
| Q1 | **Who may read help pages?** (a) Everybody, unless a page is marked. (b) Only customers. | **(a)**. Whoever cannot sign in needs them most, and search engines bring those who have the same question. |
| Q2 | **Does a fault that Innkeeper finds stand on the status page by itself?** (a) Yes, after five minutes. (b) Only once somebody of the staff says so. | **(a)**. At three in the morning nobody says so. A page that says that all is well while sites are away is worse than none. A host can choose (b). |
| Q3 | **Emails with news?** (a) Only what concerns somebody's own server. (b) Newsletters, too, with consent. | **(a)**. Newsletters need consent with proof, another way out, and statistics. There are programs for that, and a host can use one with the list of customers who agreed there. |
| Q4 | **Where does the status page live when the server is away?** (a) In a bucket at another provider. (b) On another server of the host's. (c) At a firm for status pages. | **(a)**. It costs nearly nothing, and has nothing that can break. (b) is for those with several, and can come later. Whoever has (c) already can go on: Innkeeper's page can be left out. |

## Consequences

- Tables: `help_pages`, `help_pictures`, `news`, `news_texts`, `news_read`, `status_settings`, `status_servers`, `status_entries`, `status_words`, `status_place`.
- New: `internal/answers` (help pages, news, and what stands on the status page), and `internal/statuspage`, which makes its files. A file goes into a bucket with the small client that backups have already, now `internal/bucket`, and no new dependency. The contract is `innkeeper.answers.v1`.
- **A status page that is always green is a promise.** What Innkeeper does not look at, it cannot tell: from outside, only the watchdog looks.
- **A wrong word on it is public.** There is no page before the host turns it on, and each word on it can be changed or taken away at once.

## The slice in pull requests

1. This decision.
2. **Help pages**, with those that Innkeeper brings.
3. **Pages while somebody writes**, and from tickets to pages.
4. **News.**
5. **The status page**: what it knows, words of the staff, planned work.
6. **When the server is away**: the bucket.
7. Threat note, guide, browser test, server checks.

## Not in this slice

- **Drafts of pages by an AI**, and answers from them: slice 12.
- **Versions of a page**, more languages, downloads for customers of one product: P7. Files for customers can be on a site.
- **Looking from outside** whether sites can be reached: with checks from several places, P7.
- **How many percent of a year** a server was there: once we count that from outside. A number that we give ourselves is worth little.
