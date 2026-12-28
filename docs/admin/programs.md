# Programs

Other programs can work with Innkeeper: one for the books that fetches the bills, one that watches, a script that puts a new version online. Each gets a **name** and a **key** of its own, and can do only what you tick ([ADR-0057](../adr/0057-for-other-programs.md)).

A program is not a second you. The [audit log](staff-and-roles.md) says that it was the program, and it goes on when whoever made it leaves.

## Make a program

**Programs** in the console is for owners. **Make a program…** asks for

| | |
|---|---|
| **Name** | What the audit log shows, such as *Bookkeeping* |
| **For** | All that is here, or only one project |
| **What it may do** | For each area nothing, *See*, *See and change*, or *All*. *All* has what you would have to confirm with your passkey, such as removing a customer. The page says what that is |
| **Only from these addresses** | From elsewhere, its key does nothing. Use this whenever the program runs on a server with an address of its own |
| **Its key is good for** | A year, unless you choose otherwise. All owners get an email two weeks before, and three days before |

**Then the key is shown, once.** Copy it into the program at once. We keep only its fingerprint, and nobody can read it again. All owners get an email that there is a new one, and what it can do.

**Whoever has the key can do all that is ticked**, at any hour and without a passkey. So tick little. A program that reads bills needs *Bills and payments: See*, and nothing else. Make a second program rather than one that can do two things.

What no key can do, whatever you tick: change the staff and their roles, settings, or other programs; read passwords, keys, files, mail, or what is in backups and databases; open a terminal; ask an AI; look at a customer's panel.

## Look after it

The page shows for each key when it was used last, and from where. It marks

- **programs of whoever has left**: they may have kept the key;
- **keys that nobody has used for three months**. End them if nobody knows what they are for;
- programs for a project that is gone, or somebody else's by now. They can do nothing.

**To change a key without a gap**, make a second one, give it to the program, look that it is used, and end the first. A program can have two.

**If a key got lost**, end it. That counts at once, and needs no passkey. **Stop it** has all keys of a program do nothing until you let it go on, which is good for trying out what stops working.

A key begins with `ikp_`. If you find such a text in a place where it does not belong, such as a repository or a ticket, end that key. The page shows the last four letters of each.

## Your customers' programs

A customer's owners can make programs, too, on their page **Programs**. Those see that customer's projects and bills and nothing of others: the same check decides as for people. They can be for one project only, and then have no part in bills.

You see them on the customer's page, and can stop them. What you have stopped, only you let go on. **Your customers can make programs, too** on your page **Programs** turns all of it off, and on again.

## Limits

- 50 programs of the host's, and 20 for each customer.
- 200 calls at once, and then 20 each second for each program.
