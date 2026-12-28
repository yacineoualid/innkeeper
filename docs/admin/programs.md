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

**A key cannot take what brings a project back.** With *All*, a program can remove a project. But a last backup is made first, if there is a place for backups, and its backups stay for 30 days.

What no key can do, whatever you tick: change the staff and their roles, settings, or other programs; read passwords, keys, files, mail, or what is in backups and databases; open a terminal; ask an AI; look at a customer's panel.

## Look after it

The page shows for each key when it was used last, and from where. It marks

- **programs of whoever has left**: they may have kept the key;
- **keys that nobody has used for three months**. End them if nobody knows what they are for;
- programs for a project that is gone, or somebody else's by now. They can do nothing.

**To change a key without a gap**, make a second one, give it to the program, look that it is used, and end the first. A program can have two.

**If a key got lost**, end it. That counts at once, and needs no passkey. **Stop it** has all keys of a program do nothing until you let it go on, which is good for trying out what stops working.

A key begins with `ikp_`. If you find such a text in a place where it does not belong, such as a repository or a ticket, end that key. The page shows the last four letters of each.

## What a program calls

All paths are below `/api/v1` at the panel's address. The page **Programs** leads to **What programs can call**: all calls by area, what each needs, takes and gives, and an example.

```bash
curl https://panel.example.com/api/v1/projects -H "Authorization: Bearer $KEY"
```

- **The key stands in the header `Authorization`**, and never in the address, where logs would have it.
- What is sent and what comes back is **JSON**. An answer has all its fields, also those that are empty. Only a time or an object that is not there is left out.
- Large whole numbers, such as sums of money and sizes, come as texts, because JavaScript would round them. A sum is in the smallest unit: `"units": "1190"` with `"decimals": 2` is 11.90.
- A project is called *account* in some fields.

**For tools**, `/api/v1/openapi.json` says the same in OpenAPI 3.1. Many languages have a tool that makes a client from it. Everybody can read it, without a key: it has nothing about your installation.

### If something is wrong

| | |
|---|---|
| `400` | What was sent does not fit, or it cannot be done now. The message says what is wrong |
| `401` | There is no key, or it is not good: a letter is missing, it has ended, or it is used from another address |
| `403` | The program may not do that. The message says what it would need |
| `404` | It is not there, or it is somebody else's |
| `409` | It is there already, or somebody was faster |
| `429` | Too much at once. `Retry-After` says for how many seconds to wait |
| `500`, `503`, `504` | It is our fault, or a server does not answer |

The body has a `code` for programs, and a `message` for people:

```json
{"code": "permission_denied", "message": "this program may not do that: it needs \"see\" for Servers"}
```

### If no answer comes

Then a program does not know whether the customer was made. **Send an `Idempotency-Key`** with each call that makes something: a text of your own, such as a new random number for each customer to make. If the same call comes again with the same key, it is done once, and the second gets the answer of the first, with `Idempotency-Replayed: true`. That works for a day.

- `409` with such a key: the first one is still going on, or was cut off in the middle and nobody knows how it ended. Look whether it is there. Then ask with a new key.
- `422`: the same key came with something else before.

### What stays

New calls and new fields come without notice, so **a program must not mind fields that it does not know**. What is there stays as it is: our checks compare each change with what was there before. Until Innkeeper 1.0 we may have to break that. Then the release notes say so one release before.

### Programs to copy

Four small ones are in [examples/programs](../../examples/programs/README.md): a record that proves a domain for a certificate, a new version from a build server, a month's bills for the books, and one that hears of what happens. Our checks run all of them.

### To hear of what happens

A program need not ask again and again whether something is new. It can ask for [what happened](webhooks.md#the-list) since the last time, or have you call it with a [webhook](webhooks.md).

## Your customers' programs

A customer's owners can make programs, too, on their page **Programs**. Those see that customer's projects and bills and nothing of others: the same check decides as for people. They can be for one project only, and then have no part in bills.

You see them on the customer's page, and can stop them. What you have stopped, only you let go on. **Your customers can make programs, too** on your page **Programs** turns all of it off, and on again.

## Limits

- 50 programs of the host's, and 20 for each customer.
- 200 calls at once, and then 20 each second for each program.
- 4 MB for what is sent with a call.

The threats and what is done about them are in the [threat note](../security/threat-note-programs.md).
