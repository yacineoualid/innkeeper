# What a customer sees first

Most customers have one or two websites, and look in now and then. So the panel begins with their sites: how they are, what they look like, and the one button that they came for. The design is in the [plan of the interface](../ui-plan.md#4-the-customers-first-pages-l), and the drawings came first.

Whoever knows what they want types it in [Find or do](find-or-do.md), at the top of the menu.

You see the same pages of each project, with its name above them and its [sections](hosting-accounts.md#projects-in-the-customer-panel) as tabs.

## Home

- **A sentence says how the sites are**, such as *Two of your sites are up, and one does not work.*
- **What needs them** comes next, if there is something: the first of [their list](what-needs-you.md#what-your-customers-have).
- **Their sites.** One has the whole width. Up to six have a picture each. From seven on there is a list, with what does not work on top.
- **Room in your plan**, **Kept safe** with the last seven nights, and **Lately** with the last four things that happened.

A project without a site has four ways to a first one instead: WordPress, a site that they have elsewhere, files of their own, or another app.

What a site says of itself:

| | What it means |
|---|---|
| Up | Its server asked for its first page within the last minutes, and got it |
| Ready | It is there, and nobody has asked it yet. So it is in its first minutes, or if [the check](monitoring.md#how-a-site-is-checked) is off |
| Does not work | It answered with an error, or not at all. Or its server could not set it up |
| Works in part | Its server says that something about it is wrong. The site's page says what |
| Closed to visitors | Somebody [closed it](edge.md#closing-a-site-to-visitors) |
| Waits for you | Somebody has to [show whose the domain is](customers.md#whose-domain-it-is) |
| Being set up, One moment | An app comes into it, or its server takes the last change |
| Switched off | The project is [suspended](suspending.md) |

**The numbers** are [page views](monitoring.md#page-views): how many pages somebody opened in the last 24 hours, and the line shows the last two weeks.

**The pictures** are the sites themselves ([ADR-0079](../adr/0079-pictures-of-sites.md)). The customer's browser draws each one small, in a frame in which nothing of it runs. It comes from the site as for any visitor, so it is what is there now, and no server has to take pictures. If a site forbids frames, there is the picture that it names for links, or its icon, or its first letter. A door without a light stands for one that nobody can get to.

**Edit in WordPress** signs them in, in a new tab, without a password. It takes the administrator with the same name as theirs, or else the first one. If a WordPress has several, the site's page lets them choose.

## A site's page

Its name leads there. From top to bottom:

1. **Whether it works.** If not, a yellow box says since when, what visitors see, what somebody did in the two hours before, and offers [the way back](#back-to-an-earlier-day).
2. **What it says**, for a PHP site that does not work: the last error in its log, the file and the line that it comes from, and who changed that file last.
3. **Updates** of [WordPress](wordpress.md), with one button for all of them, and [a copy to try things on](wordpress.md#a-copy-to-try-things-on).
4. **Page views** of 14 days, three months or a year. The last column is not over yet. *212 more than before* compares with as many days before that, without today.
5. Beside them: its picture and address, [fast pages](page-cache.md) as a switch, and its copies.
6. **What else you can do**: its files, its database, its logs, a mailbox, letting somebody help, and taking all of it along.
7. **How it is set up**: each setting in one line with what holds now. Behind each is a page of its own.

The page of a copy says first what it is a copy of, and what it does not do. It has no page views and no fast pages, and **Bring changes to shop** is there instead.

| Setting | What is there |
|---|---|
| Address | [Domains](hosting-accounts.md#sites), the DNS records that they need, and the address for trying it out |
| What it runs | Files, [PHP](apache-and-php.md) with its version and settings, or an app; and the folder |
| Who may come in | [Passwords and addresses](site-rules.md#who-may-come-in) for a path |
| Where old addresses lead | [Paths that lead elsewhere](site-rules.md#where-paths-lead) |
| Filter for attacks | [The filter](site-rules.md#the-filter-for-attacks), and what it saw |
| Pages for errors, and headers | [Pages of the site's own](site-rules.md#pages-for-errors), and [headers](site-rules.md#headers) |
| Parts that an app answers | [Path routes](processes.md#serving-a-web-app), such as `/api` |
| Who looks after it | Whether [its server checks it](monitoring.md#how-a-site-is-checked), and the [brake for sign-ins](guard.md#sign-ins-to-wordpress) |

**Remove the site…** is at the end, and asks first. For 30 days, it can be put back.

Each page has an address of its own, such as `/panel/projects/<project>/sites/shop/address`. Emails and lists lead to the site that they are about.

## Back to an earlier day

**Go back to last night**, or **Go back to an earlier day** for another copy, opens a window that says first what is lost: whatever came in since then, such as orders, comments and changed pages. Then the site gets its files and its databases from [that copy](backups.md), in the place of what is there. How it is now is backed up before, and kept for seven days.

- **The files** are the folder `sites/<name>`, or the one that the site has if it is elsewhere.
- **The databases** are found by their name, as Innkeeper gives them that of the site: `anna_shop` belongs to `shop`. With several others and no such name, nothing is chosen, and the window says that only the files go back until somebody chooses.
- For a site that does not work, it offers the last copy **from before that**. A later one has the same fault in it.
- For a single file, a mailbox, or the data of a container app, use the project's page [Backups](backups.md#putting-something-back).

## What happened lately

**Home → All that happened** tells what people and programs did in the project in the last 90 days, by day, for all or for sites, email, files or people ([ADR-0078](../adr/0078-what-happened-lately.md)). It is the audit log in plain words.

- What somebody did several times in a row is one line, such as *Bert Moor changed 4 files of the site shop*.
- **What you did goes by the name of your house**, not by yours. If you [looked as a customer](customers.md#see-what-a-customer-sees), the reason that you gave is there. So write it for them to read.
- **Bring it back** stands beside a site that somebody removed, for 30 days. **Have the old state back** leads to a WordPress whose update can be undone.

## Plan and use

**All about your plan and its use** has what was on the overview before: [the plan](plans.md) with every limit, [what the project's programs use](monitoring.md#a-project), its user and home directory, and for customers the way to remove it.
