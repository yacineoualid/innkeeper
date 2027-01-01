# Find or do

One field for everything: a site, a customer, a bill, or what you want to do. It is in the menu, right below the name, and **Ctrl K** opens it from anywhere, or **⌘ K** on a Mac. On a phone it is the magnifier at the top. The [rules behind it](../adr/0080-find-or-do.md) are decided, and there is a [threat note](../security/threat-note-finding.md).

Your customers have the same field, for what is theirs.

## By keyboard

Type a few letters. The first line is chosen.

| Key | |
|---|---|
| ↑ and ↓ | choose another one |
| Enter | opens it. With Ctrl, or ⌘ on a Mac, in a new tab |
| → | what you can do with it, for a customer, a site or a mailbox. With the mouse or a finger, that is the small arrow beside it |
| Backspace, in the empty field | back to everything |
| Esc | closes it |

In a [terminal](ssh-and-files.md) and in the editor for files, Ctrl K does what it always does there.

## What you find

- **What you want to do**: *mail* has **Add a mailbox** on top, *restore* **Take shop back to an earlier day**, and *smtp* the settings for emails. It opens the page with the form, or for a mailbox, a domain and a database a small window over the page where you are. It does nothing itself. What asks for your passkey asks there, too.
- **Pages** of the menu, and the settings of each site: *php* finds **What it runs**.
- **Everything that has a name**: customers and their people, sites, projects, domains, mailboxes and addresses, databases, apps, bills by their number, tickets by their number and subject, and servers.
- **These guides.** Your customers find your [help pages](help-pages.md).

Parts of words are enough, in any order. *tul shop* finds the shop of Annas Tulips, and *cafe* finds Café Lumen. It does not guess at a wrong letter.

**What is left over goes into the form.** *mailbox lea* opens the window for a mailbox with *lea* in it, *site blog* the one for a site, and *customer Moss* the one for a customer.

**Paste what somebody sent you**: an address of a page finds its site, and the number of a bill finds the bill. An address on the internet, such as `192.0.2.1`, says whether [Guard](guard.md) keeps it out, since when, and how many wrong passwords came from it. From there you let it in again, or have it never shut out.

**Go into a customer** with → to look at the panel as they see it, write to them, write a bill, or change their plan. Their sites, domains, mailboxes, bills and waiting tickets stand below.

## Who finds what

Everybody finds what they can see on the pages, too, and nothing else. A name that somebody may not see is not found, as if it were not there.

| | Find |
|---|---|
| Your staff | What their [role](staff-and-roles.md) lets them see. Whoever does not see money finds no bills |
| A customer's owners | What is in their projects, their bills, the domains that they registered here, and their tickets |
| Their other people | What is in the projects, and the tickets that they asked themselves |
| A guest of one project | What is in it. They do not learn whose it is |
| The people of a [reseller](resellers.md) | On their side, what their own customers have. In the panel, what is their own |

## What is kept

What you type is in no log. What you opened lately stands there before you type, the last three things. Only your browser knows them. It forgets them when you sign out, and after two weeks.

## What it does not find

- What is written in tickets, emails and files. The list of [tickets](support.md) looks through what is written in them.
- Part of a domain with an umlaut: *müll* does not find `müller.example`. The whole domain does.
- Bills that came [from WHMCS](leaving-whmcs.md) as papers. They stand with their customer.
