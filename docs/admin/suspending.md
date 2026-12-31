# Suspend a project

When something is wrong with a project, you can stop all of it without removing anything. The design is in [ADR-0044](../adr/0044-suspending-a-project.md).

Good reasons are:

- a site was broken into, and gives its visitors harmful files or attacks others;
- somebody has [reported](reports.md) that a site breaks the law, and you have to act;
- a customer has not paid, and does not answer. Innkeeper can do that [by itself](late-bills.md#suspending-what-is-not-paid-for), after letters that say the day.

You need the role owner or system administrator on the [staff](staff-and-roles.md).

## Suspend it

1. In the console, open **Projects → Hosting accounts**, and choose **Suspend** beside the project. Or open the project in the panel; the button is at the end of its **Overview**.
2. Choose **what is wrong**, and say **why**. Its people read this on the project's page, so say what they should do. If it is against the law or your terms, the form [asks for more](reports.md#say-why), as the law in the EU wants, and the owners always get a letter with it.
3. Otherwise, leave **Write to the customer's owners** on, and they get an email with it. They get it whichever emails they chose. This needs an [email relay](setup-and-settings.md#email-relay).

If somebody reported it, suspend it [from the report](reports.md#when-one-comes-in), so that they hear of it.

It takes some seconds. The project's page and the list then say **Suspended**.

## What stops, and what goes on

| Stops | Goes on |
|---|---|
| Its sites: visitors read that the site is not available, and not why. Search engines keep what they know | Mail comes in, and what leads elsewhere is passed on |
| PHP, apps, workers, jobs and containers. What still runs is ended | Its DNS and its certificates |
| Signing in over SSH and SFTP, to mailboxes and to webmail | Its place in the customer's [plan](plans.md) |
| Sending mail | Its backups stay. Nightly ones rest |

**Its people** see the project, with the reason, and can change nothing in it. Files, terminals, databases and downloads are closed to them. If somebody needs their data, download it for them from a [backup](backups.md). It is otherwise if you did not suspend it: for a bill that is not paid, or a product that has ended, its people can [download from its backups](backups.md#taking-data-along) themselves.

**Mail that was already on its way out still goes.** If the project sent spam, look at the server's [queue](mail.md#what-became-of-a-message) too.

**Nightly backups rest** so that the bad state does not push out the good ones. A project that you remove still gets its last backup.

## Repair a site that was broken into

While the project is suspended, nobody can use the hole, and nothing of the intruder's runs.

1. Suspend the project.
2. Look at its page **Security**: it lists [harmful files](harmful-files.md), and since when they are there. You can open its files, databases and a terminal, as always.
3. Set the files aside. With many, put the site and its database back from a [backup](backups.md) from before the first of them came.
4. Look at the SSH keys, and at who is an administrator of the site. Change the passwords.
5. Let the project go on, and update WordPress and its plugins at once. The old version has the hole that the intruder came through.

To let nobody else in while you do the last step, [close the site to visitors](edge.md#closing-a-site-to-visitors) first.

## Let it go on

**A project can be suspended for several reasons side by side**: what you wrote, a [warning of a bank](cards.md#if-a-bank-warns-you), a bill that is not paid, and a product that has ended. It goes on once none is left.

Choose **Let it go on**, in the same places. That takes away what you wrote, and that the product has ended. A bill that is not paid stays: [the payment](late-bills.md#it-goes-on-with-the-payment) ends that by itself, or more time that you give. A warning of a bank you decide under *Seller and taxes → Ways to pay*. All that ran before runs again within a minute, and the mail that came meanwhile is there. The owners get an email about this too.

## Several at once

The list under **Projects → Hosting accounts** has a search, by name, customer or plan. It can show only the projects that are **suspended**, **at their limits** or **not in order**.

Choose some, or all that are shown, and suspend them, let them go on, or give them a plan. If it does not work for one, the others are done, and the page says which one and why.

## Good to know

- **A customer can still make new projects** in the [places](customers.md#places-customers-make-projects-themselves) that they have. Take the places away if you do not want that.
- **Alerts** do not tell of a suspended site that is down.
- **A removed project that was suspended comes back suspended.** If that was because its product had ended, the days until it is [removed](renewals.md#removing-projects-whose-product-has-ended) begin again.
- Who suspended which project, when and why is in the [audit log](staff-and-roles.md#the-audit-log).
