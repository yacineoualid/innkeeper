# Customers, their people and guests

A **customer** is a company, or a person, that has projects on your server. Its people sign in to the Customer panel, see these projects, and nothing of other customers or of your servers. The design is [ADR-0034](../adr/0034-customers.md).

A **guest** is let into one project only, such as whoever builds the theme. That works on a personal server too, where there are no customers.

**For now, only let in people whom you trust.** Each project is apart from the others, with limits on processor time, memory, processes and disk space ([hosting accounts](hosting-accounts.md)). But there are no plans yet: a customer can use containers, SSH and any number of sites, and a project that reads and writes a lot on the disk, or sends out a lot, slows down its neighbours.

## Add a customer

**Console → Customers** is there if the installation's [profile](setup-and-settings.md) is one with customers. Owners and system administrators of the [staff](staff-and-roles.md) can change it; the others see it.

1. Enter the customer's name, and the email address of its owner.
2. Choose **Add customer**, and confirm with your passkey.
3. The owner gets an invitation. With an [email relay](setup-and-settings.md#email-relay), it goes out by email. Without one, the page shows a link once, for you to send over a channel that you trust.

The link works once, for 7 days. Whoever opens it makes a passkey, or signs in with the one they have. There are no passwords.

## Give it projects

On the customer's page, make a **new project**, or choose one that is there already and **give it** to the customer. **Move** gives a project to another customer, or back to you.

When a project moves, whoever could touch it before cannot any longer, its guests included. SSH keys stay, as programs may use them: look at them in the project, under **Files and access**.

Only the staff make and remove projects, and change their limits.

## Who may do what

| | Owner | Member | Read-only |
|---|:-:|:-:|:-:|
| See the projects, their sites, apps, logs, numbers and backups | ✓ | ✓ | ✓ |
| Change them; files, terminal, SSH keys, databases, downloads | ✓ | ✓ | |
| See who else is there | ✓ | ✓ | |
| Invite, change roles, remove; let guests in | ✓ | | |

A guest is a member, or read-only, in one project.

One person can be in several customers, be a guest elsewhere, and be on your staff, with one passkey for all. A customer always keeps an owner.

A customer can have 20 invitations open, and send 50 a day. They go out through your relay, so this keeps it from being used to write to strangers.

## When somebody leaves

**Remove** takes their role away. Their next click is refused, and what they have open, such as a terminal, a download or phpMyAdmin, closes within half a minute.

The page lists the **SSH keys** that they added, marked to be removed too. Leave out those that a program needs.

What Innkeeper cannot take back is what they know. Change the passwords of [databases](databases.md) that they used, and look at the administrators in [WordPress](wordpress.md).

Their account stays, as it may be used elsewhere.

## Remove a customer

A customer without projects can be removed, at the bottom of its page. Its people lose their access. If one of its removed projects comes [back from its backups](backups.md) later, it is yours.

## The audit log

Who added, renamed or removed a customer, moved a project, invited or removed somebody or changed a role is in the [audit log](staff-and-roles.md#the-audit-log).
