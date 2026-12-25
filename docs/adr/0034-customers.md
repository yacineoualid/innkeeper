# 0034. Customers

- **Status**: Proposed (decided by the owner on 2026-12-25, accepted with its merge)
- **Date**: 2026-12-25

## Context

The second slice of the [P2 plan](../p2-plan.md): people who do not work for the host sign in, and see their own projects and nobody else's.

What exists:

- **Organisations, people and roles** are in the database since P0 (ADR-0009, ADR-0010): one organisation, the host, and its staff. A project belongs to nobody in particular.
- **One interceptor checks every call** by what the contract says of the method. A method that says nothing is refused to all.
- **What it asks is whether somebody works for the host.** Of the contract's 173 methods, 105 are about projects and need `hosting.read` or `hosting.manage`. Whoever has that may touch every project.
- **Projects are apart on the server** (ADR-0005): own user, cage, limits, database users.
- **Invitations are links to pass on by hand, and only root lets somebody back in.** Both waited for email, which P1 brought.
- **Emails go to owners and system administrators** only, also about a site that is down.

### What a trial showed

A throwaway test looked at what each of the 105 methods names, with real rows of every kind in PostgreSQL:

| | |
|---|---|
| Methods that name a project, or something in one: a site, a process, a container app, a database, a database user, an SSH key, a backup | 95 |
| Methods about the caller's own open terminal or upload | 4 |
| Methods that name nothing: three lists, two helpers, and making a project | 6 |
| Called with the IDs of another customer's things, let in | 0 |
| Called by their owner, refused | 0 |
| One's own project with one thing of somebody else's in the same request, let in | 0 |
| Time that the check takes, with PostgreSQL beside it | 0.12 ms |

So one check in one place can know whose project every call is about, before the method runs.

## Decision

### Who may touch what

1. **A project belongs to an organisation**: to a customer, or to the host as all do today. It has exactly one.
2. **A person is in a customer with a role, or in one project only.**

   | Role | Projects | People |
   |---|---|---|
   | Owner | sees and changes all of the customer's | invites, changes roles, removes |
   | Member | sees and changes all of the customer's | sees them |
   | Read-only | sees all of the customer's, without files, secrets, terminals and downloads | – |
   | *In one project* | as member or read-only, in that one | – |

   One person can be in several customers, and on the staff besides. A customer always has an owner, except a new one whose owner has not accepted yet. Staff roles stay as they are, and count for all projects.
3. **The contract says what each ID in a request names**: `string site_id = 1 [(innkeeper.options.v1.names) = NAMES_SITE]`. The interceptor finds the project of *everything* that a request names, wherever it is in the message. All must be in one project, and the caller must have the method's permission there: from a staff role, from the customer that has the project, or from the project itself.
4. **Closed until it says so.** An ID field without the option, or a method that names nothing and does not say that it answers only about the caller, is refused to all but staff, and a test fails.
5. **What is not one's own does not exist.** The answer is the same as for an ID that was never given out.
6. **Some fields are for staff**: `[(innkeeper.options.v1.staff_only) = true]`. The interceptor empties them in answers to others: the server's name and ID, the list of servers, the bucket that backups go to. Customers see the names of staff, not their email addresses.
7. **Nine methods stay with the staff**, with permissions of their own, `projects.manage` and `projects.read`: making, removing, keeping and bringing back projects, their limits, and the lists of removed projects and of backup problems. The staff's roles get them with `hosting.manage` and `hosting.read`, so nothing changes for them.
8. **What is not a method gets the same check**: the two addresses for downloads ask again when a link is used, not only when it is made. Terminals, uploads, downloads and database tools of a person end when their access ends. (Today a removed member of staff cannot type any more into an open terminal, but sees what it prints for up to half an hour.)
9. **A limit per person.** Calls of signed-in people are not limited today. A customer's are, well above what the panel needs, so that nobody keeps the control plane and the agent busy.

### Customers and their people

10. **Console → Customers**, for profiles that have customers: a customer's name, its people, its projects. Staff make customers, move a project from one to another, and remove a customer that has no projects. Owners and system administrators may (`customers.manage`); the other staff see them (`customers.read`).
11. **A personal server has no customers, but a project can have guests.** *Let somebody in* on the project's page, for the friend who builds the theme. A way from a personal server to one with customers comes with slice 3.
12. **Invitations go by email**, valid for 7 days. Without a relay, the link is shown to pass on, as today. The link is made when the email is sent, and is in no job, as administrators can read those. An email has the names of the host, the customer and the inviter, and none that a mail program would make a link of. A customer can have 20 open invitations, and send 50 a day.
13. **When somebody leaves**, the page lists the SSH keys that they added, marked to be removed, and says what it cannot take back: passwords of databases and of WordPress that they know.
14. **A domain is safe from the neighbours.** A customer cannot add a name below or above a domain that another customer has, such as `login.example.com` beside `example.com`: with a wildcard in its DNS, visitors and a certificate would go to the wrong one. Domains of a removed project stay the customer's while it can come back. Staff can allow it. cPanel refuses the same [by default](https://docs.cpanel.net/whm/server-configuration/tweak-settings/domains/).

### Signing in, and back in

15. **Customers sign in as staff do**, with a passkey, at the same address (Q2). They come to the panel, staff to the console.
16. **A way back in by email** (Q1). Whoever has lost their passkeys enters their address. The answer is the same whether there is an account or not, and takes the same time. The link is valid for 30 minutes and once. It adds a passkey, ends all other sessions, and an email says that it happened and what to do if it was somebody else. Three emails an hour for an address.
    - **Not for staff**: root on the server lets them back in, as today. A mailbox must not open a whole server.
    - **A customer can turn it off for its people.** Then its owners, or for an owner the staff, have the link sent.
    - It needs a relay. Without one, root's command remains.

### Staff look at the panel as the customer sees it

17. **Look, not touch** (Q3). *Look as this customer* asks for a reason, and opens the panel with the rights of the role read-only, in that browser tab, for an hour. So files and terminals, which hold secrets, stay closed. A bar says whose panel it is, and ends it. The control plane refuses every change meanwhile, whatever the staff role allows. Who may change a customer's project does it as themselves.
18. **It is no secret.** Beginning, reason and end are in the audit log, and the customer's owners see them on the page *People*.

### The panel for customers

19. **Projects, people, one's own account.** Nothing of the server, of others, or of what the role cannot do. With several customers, projects are listed under each.
20. **Notices go to those whom they are about.** A site that is down, a certificate that cannot be renewed, a project that is full, a backup that failed: to the customer's owners, and to others of its people who want them. Staff see them in the console, and get emails only about servers, the host's own projects, and backups that fail for many. Everybody can turn off what they do not want, except what is about their own account.
21. **What is missing is said.** Until slice 3 there are limits on processors, memory, processes and disk space, but none on reading and writing, on what a project sends out, or on what it may use. The guide and the page say: only customers whom you trust.

## Questions for the owner (decided as recommended, 2026-12-25)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **How do customers get back in** who have lost their passkeys? | (a) A link by email is enough, and a customer can turn that off. (b) A link by email, and a code besides that they were given at the beginning. (c) Only when a member of staff agrees. | **(a)**. It is what people know from most services, and nobody has to be awake. Whoever reads the mailbox gets in, which is why staff are left out, sessions end and an email tells of it. [NIST](https://pages.nist.gov/800-63-4/sp800-63b.html) wants two proofs for accounts as well protected as with a passkey, so (b) is stricter. But codes get lost as passkeys do, and then it is (c) again. |
| Q2 | **Must customers have a passkey?** | (a) Yes. (b) Or a password with a code from an app. (c) Or a link by email at each sign-in. | **(a)**. A password can be guessed, reused and stolen, and here there is none. In the [FIDO Alliance's numbers](https://fidoalliance.org/passkey-index-2026/), 93 % of sign-ins with a passkey succeed, against 78 % with older second factors. Whose computer has none uses their phone. If an alpha's customers show that this is not enough, (c) is a small step, as decision 16 builds most of it. |
| Q3 | **What may staff do in a customer's panel?** | (a) Look only, for a reason that the customer can read. (b) The same, and the customer gets an email each time. (c) Act as the customer. | **(a)**. Whoever may change projects can do so already under their own name, so (c) would only make the audit log unclear. An email each time makes support shy of looking, and a customer who asked for help knows. |
| Q4 | **Who makes and removes projects** until there are plans? | (a) Staff only. (b) A customer's owners too, up to a number that staff set. | **(a)**. How many, and how big, is what a plan says (slice 3), and (b) would be built twice. |

## Pull requests

Each on top of the one before, as before.

1. This design.
2. **Whose project.** The options in the contract, the check, the staff's fields and methods, downloads and open sessions, the limit per person, and the test that calls every method as a stranger. Nothing changes for staff.
3. **Customers and their people.** The console's page, roles, invitations by link and by email, guests in one project, moving a project, and what happens when somebody leaves.
4. **The panel for customers.** Where one lands, the menu, what a role hides, the page *People*, and the rule for domains.
5. **Back in by email, and notices** to customers.
6. **Looking as a customer**, threat note, guide. The browser test gets two customers who try each other's addresses. The server checks get two projects of two customers who try each other's files, databases, ports and domains, on Ubuntu and AlmaLinux.

## Not in this slice

- **Plans, and limits for a fair share**: slice 3.
- **Roles of one's own making**, and rights for single parts of a project, such as "only the databases". The table above covers what people ask for first, and the check has a place for more.
- **Resellers** (P4), customers' own names and colours, invoices and a shop (P3).
- **A log for customers** of who did what in their projects. The audit log has it, for the host's eyes. It needs a look at what of it customers may see.
- **Deleting one's own account**, and taking one's data along: with the shop (P3), which brings the rest of the privacy work.

## Consequences

- A forgotten check closes a method. It never opens one.
- The contract shows whose a method is, so a review of a `.proto` file sees it, and slices 4 to 9 get it for one line per field.
- Every call of a customer costs one or two more small queries. Staff's calls cost nothing more.
- **Mail makes the way back in delicate** (slice 5). Who may change the password of a customer's mailbox here could have the owner's link sent to it. That slice must not send links to mailboxes that others than the owner manage.
- People with a shell on the server are strangers from now on. The cage was built and attacked for that (ADR-0005), and the external audit (before 1.0) has not been yet. The guide says so.

## Alternatives considered

- **A check in every method.** That is how most such holes come about: 105 places, of which one is forgotten.
- **Rules in the database** (row-level security). It would also hold where our code has a hole. But the job runner, the agents and the staff use the same tables with other rights, and every query would need to say for whom it runs. It can be added below this check later.
- **A service for permissions** (OpenFGA, SpiceDB), or a language for them (Cedar, OPA). Made for rules that this product does not have: ours fit in one query.
- **Methods of their own for customers.** A clean cut, and nearly the same hundred methods written, tested and documented twice.
