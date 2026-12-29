# 0065. Behind WHMCS

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P4 on 2026-12-28
- **Date**: 2026-12-29

## Context

The seventh slice of the [P4 plan](../p4-plan.md#7-innkeeper-behind-whmcs-s). A host has moved one server here, and four are still on cPanel. Their customers order, pay and write tickets in WHMCS, and that stays so for months (D4). So WHMCS has to do with a project here what it does with an account there: make it, change its plan, suspend it, let it go on, end it, and let its customer in.

WHMCS has a place for that: a *provisioning module*, a file in PHP with functions of certain names. We write it from [their documentation for developers](https://developers.whmcs.com/provisioning-modules/), and never run WHMCS ourselves ([why](../p4-plan.md#we-must-not-use-cpanel-or-whmcs-to-build-this)).

### What the documentation says

| | |
|---|---|
| [Functions](https://developers.whmcs.com/provisioning-modules/core-module-functions/) | `CreateAccount`, `SuspendAccount`, `UnsuspendAccount`, `TerminateAccount`, `ChangePackage`. Each answers `success`, or a sentence that the staff reads |
| [What they get](https://developers.whmcs.com/provisioning-modules/module-parameters/) | The number of the service and of the client, their name and email address, the domain, a user name, the settings of the product, and the address and the *access hash* of the server |
| [Signing in](https://developers.whmcs.com/provisioning-modules/single-sign-on/) | The module returns an address, and WHMCS sends the browser there |
| [Usage](https://developers.whmcs.com/provisioning-modules/usage-update/) | When its daily job runs, for each server: how much space and traffic each service used |
| [Server Sync](https://developers.whmcs.com/provisioning-modules/server-sync/) | The module lists what is on the server, and WHMCS shows what does not fit |

### What is there

Programs have keys, paths and areas ([ADR-0057](0057-for-other-programs.md)): they can make customers and projects, suspend and remove them. With these, a module could be written today. But it would need *all* of *Customers* and of *Projects*. WHMCS stands open on the internet, and takes orders and files from strangers. **Whoever breaks into it has the key**, and could then remove every project of the host, also those that WHMCS never heard of. And three things are missing: a program cannot say *this is number 4711 of mine*, cannot let a person in, and cannot ask for the usage of all at once.

## Decision

### One small door

1. **An area of its own**, *Sold in another program* (Q1), with six calls: provide, suspend, let go on, end, one, and all. A second area, *Letting customers in*, has the seventh. A key with these two can do all that WHMCS needs, and nothing else.
2. **It reaches what is its own.** Each project that came by this door belongs to the program that made it, with the number that the program has for it. To all others it is blind: it cannot see, suspend or end them.
3. **The other program's number is the name.** *Provide 4711* makes the project if there is none, and otherwise changes its plan. Asked twice, it does it once, today and in a year. So the module keeps nothing, and a WHMCS that came back from a backup finds everything again.
4. **It is not about WHMCS alone.** Blesta, HostBill, WISECP and what hosts wrote themselves need the same seven calls. The module for WHMCS is the first that uses them, and the guide says how to write another.

### What happens

5. **Provide** makes, in one step: a customer for the client, unless there is one with that number; a project with the plan, on a server that Innkeeper chooses; and a site for the domain, empty and with PHP. The domain works once it leads here.
6. **The plan stands in the product** in WHMCS, by its name. If there is none of that name, the answer lists those that there are.
7. **Suspend** has a reason of its own beside those of the staff ([ADR-0044](0044-suspending-a-project.md)). So *let go on* ends this one, and a project that the staff suspended for spam stays closed, although its bill was paid.
8. **End** is what *Remove* is in the console: a last backup first, if there is a place for backups, and 30 days in which the host can bring it back. No key can shorten that.
9. **Another plan** applies at once, if what is there fits into it. If not, the answer says what is too much.

### Letting customers in

10. **A click in WHMCS opens the panel** (Q2). Innkeeper gives the module an address that works once, and for a minute.
11. **It lets in who comes from WHMCS, and nobody else.** The person has the client's email address, and is an owner of that customer alone. If the address belongs to somebody on the staff, or to somebody who has other customers here, the link is refused: they sign in with their passkey. Otherwise whoever has the key of WHMCS could change an email address there, and be the host. For the same reason it opens no customer who has something here that the program does not look after.
12. **What is sensitive still asks for a passkey**, such as removing something for good, or new keys. Whoever has none can make their first one, as the panel offers from then on. After that, they can come without WHMCS.
13. **Each such sign-in is in the audit log**, with the program's name, and ends after a day. When the host stops the program, all of them end at once. A host who does not want it leaves the area out, and then the button leads to the page where people sign in.
14. **No email from us at the beginning.** WHMCS writes its own welcome. The guide has a text for it, as the usual one names a password, and here there is none.

### Accounts that moved here

15. **A project that came from cPanel has a service in WHMCS already** (Q3). The host chooses, on the page of the program, which projects it shall look after, and confirms that with a passkey. When the host then gives the service to our module, WHMCS asks for number 4711 with its user name and domain. If a project that was given to the program has both, it is that one.
16. So nothing is made twice, and the customer keeps the service, its price and its bills.

### The module

17. **`modules/servers/innkeeper`**: one file, no library, in a PHP that every version of WHMCS understands which still gets updates. It has a licence that lets anybody change it (Apache-2.0), as it runs inside a program that is not free.
18. **It says what is wrong in a sentence** that the staff can act upon. The key never gets into WHMCS's log of modules.
19. **It refuses to speak without encryption**, and checks the certificate, whatever WHMCS has ticked.
20. **In the client area**, a customer sees space and traffic, and the button for the panel.
21. **It comes with each release**, as `innkeeper-whmcs-VERSION.zip`, and speaks only `/api/v1`, where [what is there stays](0057-for-other-programs.md). So neither has to be updated at the same hour as the other.

### How we know that it works

22. **Our checks call it as the documentation says that WHMCS does**, with PHP of each version that WHMCS supports, against a real control plane, on both systems.
23. **Nobody of us has seen it in a WHMCS.** The guide says so. The first try is on a pilot host's own test copy.

## Questions for the owner (decided as recommended, 2026-12-29)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **Which way does WHMCS come in?** | (a) A small door of its own, that reaches only what came by it. (b) The paths that all programs have. | **(a)**. With (b), nothing had to be built here, and a stolen key could remove everything. |
| Q2 | **How do customers get from WHMCS to the panel?** | (a) A link lets them in, without what is sensitive. (b) The link leads to the page where one signs in with a passkey. | **(a)**, and the host can turn it off. It is what they know from cPanel. With (b), hundreds of customers have to make a passkey before they can look at their site. What a stolen key gains by it is less than it gains with cPanel today, where it is root. |
| Q3 | **How does WHMCS find projects that came from cPanel?** | (a) The host gives them to the program first. (b) By user name and domain, whichever they are. | **(a)**. With (b), a stolen key could take over every project whose name and domain one can guess. |
| Q4 | **What if somebody ends a service in WHMCS by mistake?** | (a) The project can be brought back for 30 days, as always. (b) It only gets suspended, and somebody has to remove it here. | **(a)**. (b) is a second list that nobody looks after. |

## How

- **`internal/elsewhere`**, contract `innkeeper.elsewhere.v1`, area `elsewhere`, paths below `/api/v1/elsewhere/services`.
- Tables: `elsewhere_clients` (program, number, customer), `elsewhere_services` (program, number, project), `sign_in_links` (hash, person, program, until, used).
- **A removed project frees its number.** If WHMCS makes the service again, there is a new project. If the host brings the old one back, it is found again.
- **The check of whose a project is** goes through the program, before the method: there is no path here that takes the ID of a project.
- A session that began with such a link says so. Everything that asks for a passkey asks for it as ever, as it never had one.
- **Customers have unique names here**, and clients there have not. The second *John Smith* becomes *John Smith (4712)*.
- **Tests**: every method with the key of another program; a client whose address is the owner's; a link that is used twice, late, or by somebody who is signed in already; WHMCS that asks ten times at once.

## Pull requests

1. This decision.
2. **The door**: contract, tables, the calls, signing in, giving projects to a program, its page.
3. **The module**, with its tests in PHP, the guide, the threat note, and the server checks on both systems.

## Not in this slice

- **Orders, prices, bills and tickets** stay in WHMCS, and Innkeeper does not look at them. Slice 12 reads a WHMCS that is to be left.
- **Extras that somebody orders in WHMCS**, such as more space. Each plan is a product there.
- **Domains.** WHMCS has its own modules for registrars.
- **Resellers in WHMCS.** They come with [slice 10](../p4-plan.md#10-resellers-l).

## Consequences

- A host can move one server at a time, with one place to order and pay.
- There are two programs that know who a customer is. A new email address in WHMCS comes here with the next call, as long as the person has no passkey here. Whoever has one looks after their address themselves: with the address, one gets back in, so a stolen key must not change it.
- WHMCS decides whether a project is there. If somebody removes one here, WHMCS goes on billing for it. Its *Server Sync* shows that, and the console says before that it is sold there.
- We promise that a program of others can work with ours, without being able to try it. The first host who uses it will find something.
