# 0057. For other programs

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P3 on 2026-12-26
- **Date**: 2026-12-28

## Context

The thirteenth slice of the [P3 plan](../p3-plan.md#13-for-other-programs-m). A host has other programs: one for the books, one that watches, one in which the staff talk. A customer has a script that puts a new version online, and one that writes a DNS record for a certificate. Today none of them can speak with Innkeeper. It has an interface, which its own pages use ([ADR-0002](0002-api-contract.md)): 555 methods, in JSON over HTTPS. But whoever calls it has to have signed in with a passkey, which a program cannot.

ADR-0002 promised three things for P3: paths as people know them from other services, a description that tools can read, and keys. This slice brings them, and the other direction, too: Innkeeper tells a program that something has happened.

### What others do

| | |
|---|---|
| [cPanel](https://docs.cpanel.net/cpanel/security/manage-api-tokens-in-cpanel/) | A token of a customer's can do nearly all that the account can. It ends after a year unless somebody chooses otherwise |
| [WHMCS](https://developers.whmcs.com/api/access-control/) | Credentials belong to a member of the staff. By default, only certain IP addresses get in. A call is a form with the name of an action, and not a path |
| [Stripe](https://docs.stripe.com/keys/restricted-api-keys) | *Restricted keys*: for each kind of thing nothing, reading, or writing. When a key is changed, the old one can go on for up to seven days |
| [GitHub](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens) | A token belongs to a person, and stops when that person loses their access. For what is to go on for years, GitHub recommends an app instead, which belongs to nobody in particular |

A key that somebody finds does whatever it can do, at any hour, and without a passkey. So three things matter: **that it can do little, that one sees what it does, and that it can be changed without fear**.

## Decision

### What programs can call

1. **The contract says it of each method** (Q2). A method gets an option with its path and its *area*, such as DNS. Without one, no key can call it, whatever its rights. So a new method is closed to programs until somebody decides otherwise, as it is closed to people until its contract says who may call it.
2. **145 methods are in** (of 577): customers, projects, sites, DNS, mail, apps, databases, backups, what is sold, bills and payments, domains, tickets, and how the servers are.
3. **Never in**: the staff and their roles, passkeys and sessions, the settings, the recovery kit, keys and passwords of any kind that Innkeeper keeps, terminals, what is in files, looks at a customer's panel, language models, and programs themselves. A key can make no other key, and no person.
4. **Paths as others have them**, below `/api/v1`: `GET /api/v1/projects/{projectId}/sites`. It is the same method that the page calls, with the same checks. In between is a small layer of our own, which makes a call of a path. Whoever likes types better uses the contract with the same key.
5. **A description for tools and for people.** `/api/v1/openapi.json` is made from the contract (OpenAPI 3.1), with its words. A page in the console and in the panel shows it, with the area that each call needs.
6. **What goes wrong** comes with the usual number, and in JSON with a word for programs and a sentence for people.
7. **Asking twice does it once.** If a program hears no answer, it does not know whether the customer was made. With an [`Idempotency-Key`](https://datatracker.ietf.org/doc/draft-ietf-httpapi-idempotency-key-header/) in the header, the second call gets the answer of the first, for a day. If nobody knows how the first ended, it says so, and does nothing.
8. **What is there stays.** Within `v1`, things are added, and nothing is taken away or means something else. Our checks compare each change with what was there. Until Innkeeper 1.0 we may have to break that. Then the release notes say so one release before.

### Programs and their keys

9. **A program is somebody of its own** (Q1). It has a name, such as *Bookkeeping*, and the audit log has that name. It is nobody's second self: if whoever made it leaves, it goes on, and the page still says who that was.
10. **A host's program** is made by an owner, and sees what is the host's. **A customer's** is made by an owner of the customer (Q3), and sees that customer's projects, or only one of them. The host can turn that off for its customers, and stop any program.
11. **It can do what is ticked, by area**: nothing, *see*, *see and change*, or *all*. *All* has what a person would have to confirm with their passkey, such as removing a project. There is nothing ticked at first.
12. **For a customer's program, the same check decides as for a person** ([ADR-0034](0034-customers.md)): whose project is it? What is ticked only takes away from that. A test goes through all methods with a key, as it does with people.
13. **Making one takes a passkey.** The key is shown once, and we keep only its fingerprint. All owners get an email. A key begins with `ikp_` and ends with a check sum, so that programs which look for lost keys find it, and so that ours takes it out of what goes to a language model.
14. **A key ends after a year**, if nobody chooses another day or none. The owners get an email two weeks and three days before. **A program can have two keys at a time**, so one can be changed without a gap.
15. **From where**: a list of addresses or networks, if somebody wants that. From elsewhere the key does nothing.
16. **The page shows** when each key was used last and from where, and marks those that nobody has used for three months. If somebody leaves the staff, it names the programs that they made, as they may have kept a key.
17. **A key counts only in the header `Authorization`**, never in an address, where logs would have it. A call with a key never falls back on who is signed in in a browser. Pages of other sites still cannot call the interface.
18. **Limits**: 200 calls at once and then 20 each second for each program, as for people. The answer says how long to wait.

### What happened, for programs

19. **A list of what happened**: a customer, a project, an order, a subscription, a bill, a payment, a domain, a ticket has come, changed or gone; a backup failed; something is wrong on a server, or is right again. There are 44 kinds. Each entry is written together with the change itself, so none is lost and none is made up.
20. **An entry has IDs, and nothing of people** (Q5): what kind, when, which project, which customer. Whoever wants to know more asks with a key, and gets what that key may see. So no name and no sum goes to an address that somebody mistyped, and it does not matter if two entries arrive in the wrong order.
21. **Two ways to hear of it.** A program asks for all since the last one that it knows, for up to 30 days. Or Innkeeper calls an address of the program: a *webhook*.
22. **Signed as others do it.** Webhooks go by [Standard Webhooks](https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md), for which there are libraries in most languages. Each address has a secret of its own. If it is changed, both count for a day.
23. **If nobody answers**, it tries ten times within three days, later each time. If an address has failed for five days, it is turned off, and the owners get an email. Meanwhile it gets one try at a time, so a dead one costs nothing and holds up nobody.
24. **It cannot be used to reach inside.** Only `https`, and only public addresses. That is checked at the moment of connecting, so a name that changes its address does not help. An owner can allow a machine in their own network by name. What clouds have at `169.254.169.254`, never. This server itself only at its public address and port 443, where every visitor comes, too: so a site that runs here can take webhooks. It does not go where an answer sends it.
25. **The page shows each delivery** for 30 days: what was sent, what came back, and *Send again*. *Try it* sends an entry that says that it is a trial.
26. **They are for the host at first** (Q4).

### For those who write programs

27. **A guide** with examples that our checks run: a record for a certificate, a new version from a build server, the bills of a month, and how to check a signature.
28. **How to write a payment service or a registrar** stands in guides already ([payments](../payment-services.md), [registrars](../registrars.md)). They stay parts of Innkeeper, and do not run beside it.

## Questions for the owner (decided as recommended, 2026-12-28)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **Whose is a key?** | (a) A program's, which is somebody of its own. (b) A person's, with at most their rights. | **(a)**. With (b), the books stop on the day on which whoever set them up leaves, and the audit log says that this person did it all. GitHub has (b), and recommends something else for programs that stay. |
| Q2 | **Which methods?** | (a) About 130 that we choose. (b) All. | **(a)**. What others build on has to stay as it is. Our pages want to change theirs. And some, such as roles and settings, are nothing for a key. What is missing can be added any day. |
| Q3 | **Can customers have keys?** | (a) Yes, unless the host turns it off. (b) Only the host. | **(a)**. cPanel has it, and for developers it is the reason to have an account. The checks are those that hold for people. |
| Q4 | **Who gets webhooks?** | (a) The host first. (b) Customers, too. | **(a)**. With (b), strangers have our server call addresses of their choice. A customer's program can ask for what happened in the meantime. |
| Q5 | **What is in a webhook?** | (a) IDs. (b) All about it. | **(a)**, for the reasons in decision 20. It costs whoever writes a program one call more. |
| Q6 | **Apps with a sign-in of their own (OAuth), and a door for AI agents (MCP)?** | (a) Later, on top of this. (b) Now. | **(a)**. Both need areas, keys and paths first. OAuth is for programs that many hosts use, and there are none yet. |

## How

- **The option** is `(innkeeper.options.v1.program)`, with a path, an area and nothing else. ADR-0002 had `google.api.http` for the paths. Ours has both in one place, and no contract of others that all our code would then carry. Other tools read the OpenAPI document in any case.
- **The layer for paths** is `internal/rest`: Go's own router, and about 300 lines that put path, query and body into the method's request. [Vanguard](https://pkg.go.dev/connectrpc.com/vanguard) does that too, and much more. It says of itself that it is not stable yet.
- **A program is a row among the users**, without an email address and without a passkey, so everything that says who did something works as it is. It has a role of its own, `program`, in the host's organisation or in a customer. Lists of people, notices, and the counts of owners leave it out.
- **`internal/programs`** has programs and keys, and `internal/hooks` what happened and the webhooks. The contract is `innkeeper.program.v1`.
- **What happened** is written by triggers of the database, on the tables themselves. The design had the audit log's own function do it. But some changes have no audit event, some events do not name what they are about, and a new part of Innkeeper could forget it. One place gives out the order afterwards, one transaction at a time: two changes that overlap could otherwise have a program miss one.
- Tables: `programs`, `program_keys`, `program_answers` (sealed, for a day), `happenings`, `hooks`, `hook_deliveries`.
- **Tests**: every method is called with a key that has nothing ticked, with one that has the wrong area, and as a customer's program about somebody else's project. The OpenAPI document is compared with the one before. A made-up receiver answers too late, too much, somewhere else, and from an address inside.

## Pull requests

1. This decision.
2. **Programs and keys**: the option, the check, the pages.
3. **Paths and the description**: `/api/v1`, asking twice, the page that shows it.
4. **What happened**: the list, and webhooks.
5. Threat note, guide with its examples, browser test, server checks.

## Not in this slice

- **OAuth and MCP** (Q6), and ready-made libraries: tools make them from the description.
- **Commands for `ik`** beyond those that it has. The paths come first.
- **Programs that run inside Innkeeper**, and a shop for them. That stays where the [development plan](../02-development-plan.md) has it.
- **Messages to Slack, Teams or Discord.** They want sentences, and each its own form. It comes with the other ways to be told (P7).

## Consequences

- What is once in `v1` is hard to change. The names are those of the contract, also where they are not the best: some answers say *account* for a project. The description says so.
- Each new method raises the question whether programs may call it. No is the answer that needs no work.
- A key is a password that people put into other programs. It will get lost now and then. What that costs depends on what is ticked, and the page says so where one ticks.
- The control plane calls addresses out there that staff choose. That is new, and the threat note has a part of its own for it.
