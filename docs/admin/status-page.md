# Status page

When something does not work, many ask at once. A status page tells all of them, and does so before you are awake ([ADR-0055](../adr/0055-answers-before-the-question.md)). It is under **Help and news**, **Status page** in the console.

> **Being built.** For now the page is on your own server. When that is away, so is the page. The next step puts a copy into a bucket at another provider.

## Turn it on

There is no page until you want one. **Show a status page** puts it at `/status/` on your panel's address, such as `https://panel.example.com/status/`. Everybody can read it.

First say what your servers are called there. Host names are nobody's business, so without a name of yours they are *Server 1*, *Server 2* and so on. With one server, the page needs no name for it.

## What it says

- **How things are**: for each server *Websites*, *Email* and *Databases*, if it has them. *The panel* and the *Name servers* are one for all.
- **What goes on**, with what you say about it.
- **Planned work** of the next week.
- What was in the last 90 days.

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

## In your customers' panel

Whoever has a project on that server sees it on their first page and above the form for a [ticket](support.md), with your last words.

## Who may do what

Owners, system administrators and the role *Support*. The [audit log](staff-and-roles.md) has who changed what.
