# Status page

When something does not work, many ask at once. A status page tells all of them, and does so before you are awake ([ADR-0055](../adr/0055-answers-before-the-question.md)). It is under **Help pages and news → Status page** in the console.

## Turn it on

There is no page until you want one. **Show a status page** puts it at `/status/` on your panel's address, such as `https://panel.example.com/status/`. Everybody can read it.

First say what your servers are called there. Host names are nobody's business, so without a name of yours they are *Server 1*, *Server 2* and so on. With one server, the page needs no name for it.

## What it says

- **How all is, in one sentence**: *Everything works*, or for example *Email has trouble*, and that all else works.
- **What goes on**, with what you say about it.
- **How things are**: for each server *Websites*, *Email* and *Databases*, if it has them. *The panel* and the *Name servers* are one for all. Beside each stands how it was on each of the last 90 days. A day counts as bad if something was wrong for five minutes. Work that you announced does not count. Days before the server was there are grey.
- **Planned work** of the next week.
- What was in the last 90 days, one by one.

It has your name, and a door in [your colour](brands.md) with its first letter.

It is in English and German, and each time is that of the reader's computer. An open page looks again each minute. It sets no cookie, nobody is counted, and nothing comes from elsewhere. Programs that read feeds find `feed.xml` beside it.

### What Innkeeper finds by itself

What has been wrong for five minutes stands there by itself, with the time at which it began, and that it is over once it is:

| What Innkeeper sees | What the page says |
|---|---|
| A server says nothing | All that it has is away |
| The edge does not run | Websites are away |
| Apache | Websites have trouble |
| MariaDB | Websites and databases have trouble |
| PostgreSQL | Databases have trouble |
| The mail server | Email is away |
| The server for mailboxes, or the spam filter | Email has trouble |
| The name server | Name servers have trouble |
| Innkeeper itself was away for five minutes | The panel was away. If the server had started anew, all of it |

One customer's site, a full disk, or that the filter for attacks does not run, is not there: the first concerns one, and the others help nobody but attackers.

**It sees from inside.** If nobody reaches your server because of your provider's network, Innkeeper does not notice. Say so yourself.

If you would rather look first, turn off *What Innkeeper finds stands there by itself*. Each fault then waits until you **Put it on the page**. At night, nobody does.

## Say more

- **Say something about it…** adds what you know, in English, German or both. Say what people notice, and when you will write again. With *It is over* the fault ends.
- **Something is wrong…** is for what Innkeeper did not find.
- **Change it…** corrects what a fault is about, how bad it is, and since when.
- **It is a false alarm** takes away what Innkeeper found. You can take that back.

## Plan work

**Plan work…** asks where, what may not work meanwhile, from when to when, and what you do. It stands on the page from a week before. **What fails meanwhile is part of the work**, and is no fault of its own. If it still fails after the end, it becomes one.

The owners of the customers there get a letter, a week before at the earliest, in the language of their bills and with times in your time zone. If you change the work after that, you can send them a new one. If you delete it, you can tell them that it does not take place.

## When your server is away

The page at `/status/` is on your own server. When that is away, so is the page, and that is when most people look for it. So have Innkeeper keep a copy in a **bucket at another provider**. Nothing in it can break. Innkeeper writes about 45,000 tiny files a month there, over each other, and reads them as often. That costs little where one pays by use. Some providers have a basic price.

**Connect a bucket…** is at the end of the page *Status page* in the console, for those who may change the settings. Before you click it:

1. **Take another provider** than the one that has your server.
2. **Make a new bucket** there, for this page alone, and let everybody read it. That is a setting on the provider's page. Innkeeper does not change it.
3. **Make a key** that may read, write and delete in this bucket, and nowhere else.

| Provider | To let everybody read it | Address for visitors |
|---|---|---|
| Hetzner Object Storage | Visibility: *Public* | Leave it empty |
| Backblaze B2 | *Files in Bucket are: Public* | Leave it empty |
| Cloudflare R2 | Give the bucket a *custom domain* | That domain, such as `https://status.example.com/` |
| Amazon S3 | Turn *Block Public Access* off for the bucket, and add a policy that lets everybody do `s3:GetObject` | Leave it empty |

Innkeeper was tried with a storage of our own that speaks the same language, and with none of these firms yet. Tell us how it goes.

Innkeeper then puts the page there and reads it as a stranger does. If something is not right, it says what, and nothing is connected. **It refuses a bucket that has backups in it**, as everybody can read this one, and it refuses to put backups there later.

From then on:

- What changes is there within half a minute. Each minute, the page there hears that your server lives.
- **If it hears nothing for four minutes, it says so in large letters**, and since when. It no longer claims how things are. If you have a [watchdog](monitoring.md#if-innkeeper-itself-is-gone), it adds that somebody gets an alarm.
- Links to the status page lead there: in the panel, in the shop, in emails about faults and planned work, and on the page that visitors see when a site does not answer.
- If something is wrong with the bucket, the console says what. After an hour, the staff who want emails about servers get one, and links lead to the page on your server until it works again.

A domain of your own for it, such as `status.example.com`, is easier to remember. **Do not have its DNS on the server that it is about.**

### A word from your phone

When the server is away and you know more, write a file `note.txt`, and put it into the bucket on your provider's page, beside `index.html`. Whoever has the page open reads it within a minute. To say something else, put the changed file there.

The page shows it as plain text, and only while it hears nothing from the server. A note that is older than the silence is from the last time, and is not shown. So you need not delete it.

Download the [recovery kit](recovery.md) again once the bucket is connected: it has the address and these words, too.

### Without it again

**Disconnect the bucket…** deletes the page there, and forgets the key. If Innkeeper cannot delete it, it says which files are left. Delete them yourself, or visitors read there for ever that your server is silent. **Take the page away** in the settings deletes it there, too, and keeps the bucket connected.

## In your customers' panel

Whoever has a project on that server sees it on their first page and above the form for a [ticket](support.md), with your last words.

## What could go wrong

Whoever has the key of the bucket speaks with your voice there, and so does whoever gets into your account at that provider. Give that account a second factor. What else could go wrong, and what stands against it, is in the [threat note](../security/threat-note-answers.md).

## Who may do what

Owners, system administrators and the role *Support*. Connecting a bucket is for owners and system administrators, and asks for the passkey again. The [audit log](staff-and-roles.md) has who changed what.
