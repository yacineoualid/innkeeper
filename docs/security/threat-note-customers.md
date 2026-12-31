# Threat note: customers

Until P2, everybody who could sign in worked for the host. Since [ADR-0034](../adr/0034-customers.md), customers, their people and guests of single projects sign in too. They are strangers to each other and to the host. This note covers what is new with that:
- whose project a call is about (`internal/auth/projects.go`, `internal/access`), customers and their people (`internal/customers`), guests;
- projects that customers make themselves (`internal/hosting/places.go`), and a personal server that lets customers in (`internal/setup/customers.go`);
- domains beside those of others (`internal/hosting/beside.go`);
- projects that the staff suspend ([ADR-0044](../adr/0044-suspending-a-project.md), `internal/hosting/suspend.go`, `internal/agent/held.go`);
- the way back in by email (`internal/identity/backin.go`), and who gets which notices (`internal/notices`);
- staff who look at the panel as a customer sees it (`internal/auth/look.go`).

How people sign in is in the [identity note](threat-note-identity.md). How projects are kept apart on the server is in those on [isolation](threat-note-isolation.md), [web files](threat-note-web-files.md), [PHP](threat-note-php-sites.md), [databases](threat-note-databases.md), [SSH and files](threat-note-ssh-terminal-files.md), [processes](threat-note-processes.md), [containers](threat-note-containers.md) and [backups](threat-note-backups.md): they took hostile projects for granted from the start.

It is listed for the external security audit.

## Assets

- **Each customer's projects**: files, databases, secrets, backups, visitors.
- **What the host has and does**: servers and their names, other customers, the place where backups go, the staff's addresses.
- **People's accounts**: with one passkey, somebody may be with several customers, and on the staff.
- **Customers' trust** that the host's staff do not look in secret.

Who attacks: a customer or one of their people, a guest, somebody who was one, whoever reads the mailbox of one of them, and a member of the staff who goes beyond their task.

## Threats and mitigations

### Whose project it is

| Threat | Mitigation | Test |
|---|---|---|
| Somebody touches a project that is not theirs, by its ID or by the ID of something in it | The contract says what every ID in a request belongs to. Before a method runs, the interceptor finds the project of all of them; they must be in one, and the caller must have the method's permission there, from the staff, from the customer that has the project, or in the project itself ([ADR-0034](../adr/0034-customers.md)). The control plane does not start with a method that customers could call and that does not say it | `TestStrangers` calls every method of the contract with somebody else's IDs, alone and mixed with one's own; `TestCheckNames`, `TestAccess` |
| [What happened lately](../adr/0078-what-happened-lately.md) tells a customer of others, of the host's own affairs, or who of the host's people did something | An entry is read only if the project was this customer's at that moment. What is told is a list, and all else is left out. For whoever is not one of theirs, it says the name of the house. No address is in it | `TestListLately`, `TestAnotherCustomer`, `TestEveryActionIsToldOrLeftOut` |
| Trying IDs shows what others have | What is not one's own is answered as what does not exist, word for word | `TestStrangers` |
| Answers tell customers of the server or of the host's bucket | Such fields are marked in the contract, and emptied in answers to those who are not on the staff | `TestOneIsLetIn` |
| A new method forgets the check | An ID in a request without a word on what it names closes the method to all but staff, and a test fails. So does a method that names nothing | `TestEveryMethodHasARule`, `TestStrangers`: both go through the whole contract |
| Somebody who lost their access goes on with what they have open | Terminals, uploads and downloads look every 10 seconds whether their person may still manage the project, and whether the session is good. Nothing typed or uploaded is taken from the first moment. A download link asks when it is used, too | `TestAccessEnds` (hosting, download), `TestWatch`, `TestAccess` |
| A guest of one project gets at the customer's others, or reads who else is there | A guest's role is in the project alone. What names the customer does not exist for them | `TestOneIsLetIn` |
| A customer takes more than their plan has, by many calls at once or by a method that nobody thought of | What is made takes its place in the transaction that makes it, under the project's lock. A test calls every method that makes something on a project whose plan is full, and fails for a new one that it does not know. Plans and limits are changed by staff only (`plans.manage`, `projects.manage`) | `TestFullProject`, `TestPlans`, `TestStrangers` |
| A customer makes projects without end, or with a plan that they were not given | Only owners make them (`projects.make`), in places that the staff gave them. The free place is looked for while the customer is locked, in the transaction that makes the project. A plan without a place is answered as one that does not exist. At most 20 a day, as each uses up a user ID for good | `TestPlaces`, `TestPlacesAtOnce`, `TestProjectsADay`, `TestOneIsLetIn` |
| Somebody with an owner's passkey removes all that the customer has | Owners remove only what is in their places, with a passkey used in the last 10 minutes. A last backup comes first and is kept for 30 days, also where they would rather not: removing backups is for the staff | `TestPlaces`; the browser test |
| A server gets customers while its projects may use all of it | The page that lets customers in lists these projects until each has limits. All projects together never get the memory that the server needs | `LetCustomersIn.test.tsx`; `share.sh share-memory` |
| A plan without SSH is got round with a key or a terminal | Keys are kept from the server, adding one and opening a terminal are refused | `TestSSHOfAPlan`, `TestFullProject` |
| A site that was broken into sends spam, and nobody takes mail from this server any more | With a plan, no program of the project's reaches port 25 of another server, containers included. It is a rule of the kernel's firewall for the project's user, loaded at boot before the network, and again if somebody empties the rule set | `TestOutboundRules`, `TestOutboundKeep`; `share.sh share-limits` |
| A project attacks other servers from here, or fills the table of connections that all share | With a plan, at most 100 new connections a second, after the first 200 | `TestOutboundRules`; `share.sh share-limits` |
| A project writes or sends so much that others wait | A limit on the disk's bytes and operations in the project's slice, and one on what its user sends. The limits of the plan hold for all its programs together | `TestDropInContent`, `TestFairShare`; `share.sh share-limits` |
| A project's long questions take the processor from the databases of all | Each look, four times a second while a server works, moves the threads and processes that work on a question of more than a quarter of a second into the project's control group, which has the project's limit. The agent looks after the limit each time, as `systemctl daemon-reload` takes it away. An agent that stops lets go; one that was killed leaves a limit behind, never a question without an answer, and tidies up when it starts | `TestDBShare`, `TestDBShareProblems`; `share.sh share-databases` |
| A project takes all connections of a database server | The servers have room for 1,000 and 500. A project's users may have as many together as its plan says: the server refuses one user more, and the agent closes the newest of several users | `TestDBConnections`, `TestDatabaseUserConnections`; `share.sh share-databases` |
| Many visitors on one project's slow pages take Apache's workers from all | Each project has places with Apache, at most as many as its plan says | `TestPHPShare`, `TestEdgePlaces`, `TestCacheAndPlaces`; `share.sh share-visitors` |
| A customer adds hundreds of domains, and uses up the certificates of all | At most 20 new domains within an hour in a project. Removing some makes no room | `TestNewDomainsAnHour` |
| Somebody enters a domain that another left at this server, and gets its visitors, a certificate and its mail | Nothing is served under a domain that led here before it was entered, until a record in its DNS has a word that is made for this customer, or the staff say so. If the DNS does not answer, it waits | `TestLeftDomain`, `TestLeftMail`, `TestStaffKnow`; the browser test (`shop.sh shop-waits`) |
| Somebody enters others' domains first, to keep them out or to wait for their visitors | The record in the DNS gets a domain from whoever never showed that it is theirs, with the names below it, and they are told | `TestTakenBack`, `TestBareName`, `TestSoldDomain` |
| A project's program asks what another project opens on the server, such as a Redis without a password | Once there is a customer's project, a program in the kernel looks at whatever projects send over the loopback, asks who listens there, and drops what is for another project: TCP and UDP, IPv4 and IPv6, at every address of the server. It goes by the control group of both, which nobody can leave. What has options in its header, or is neither TCP, UDP nor ICMP, is dropped as well. It is loaded at boot before anything of a project runs, and again within half a minute if it goes | `TestNeighbours`, in the kernels of both systems; `TestApart`; `share.sh share-apart` |
| A project's program attacks what trusts the server's own network, or reads the keys that a cloud provider tells the server | Customers' projects reach no private network, no multicast, and none of the addresses at which providers tell a server about itself. Who resolves names there answers on port 53 alone. The host can open single addresses, but not the latter | `TestInsideRules`, `TestCheck` (inside), `TestInside`; `share.sh share-apart` |
| A project guesses passwords on other servers, and this one lands on lists | At most ten new connections a minute to where others sign in | `TestInsideRules`; `share.sh share-apart` |
| A customer keeps the control plane busy with calls | Each person who is not on the staff may make 200 calls at once, and 20 a second after that. Terminals and uploads have limits of their own | `TestPeopleLimit` |

### Suspended projects

| Threat | Mitigation | Test |
|---|---|---|
| A project that was broken into goes on attacking others, through a program that nobody knows of, or one that starts again by itself | The agent stops the project's systemd slice, in which all its processes live, containers and sessions over SSH too, and kills what its user runs outside it. What starts by itself is taken out before: its units, its timers and its PHP pool. If something does not end, the project shows as failed, and it is tried again | `TestSuspendedAccount`, `TestSuspendedProcess`; `suspend.sh suspended` looks for 15 seconds whether anything comes back |
| Its people go on by a way that nobody thought of, or let it go on themselves | In a suspended project, customers and guests have the permissions to see and no others. It is decided in the one place that every method and every open terminal, upload and download asks. Suspending and letting go on are for staff who may manage projects, with a fresh passkey | `TestSuspendedProject` calls the whole contract as its owner; `TestAccess` |
| Spam goes on from its mailboxes | No password fits any more. Whoever is signed in is signed out, and `ik-mail` refuses what they send, message by message | `TestClosed`; `post.sh post-suspended` |
| Its good backups are pushed out by bad ones | Nightly backups rest. One by hand pushes out none | `TestMissingBackups` |
| Visitors learn what the host and the customer have to settle | The page for visitors says that the site is not available, and nothing else. The reason goes to the project's people. Who of the staff did it is for the staff only | `TestClosedSite`, `Suspend.test.tsx`; `suspend.sh suspended` |
| Somebody with a passkey of the staff's stops all customers | Accepted, as they could remove the projects too. It asks for a passkey used in the last 10 minutes, is in the audit log, and is undone in a minute | `TestSuspend`, `TestConsoleRules` |

### People

| Threat | Mitigation | Test |
|---|---|---|
| A member makes themselves an owner, or an owner locks everybody out | Only owners invite and change roles, nobody changes their own, and a customer keeps an owner | `TestPeople` |
| An invitation goes to a wrong address, or is read by somebody else | It is valid 7 days and once, and can be cancelled. With a relay it goes by email only, and the link is in no job. An address with an account accepts only when signed in as it | `TestEmails`, `TestCustomersInvitations` |
| Invitations are used to write to strangers in the host's name | 20 open and 50 a day for each customer. The email says who invites whom to what, and leaves out a name that a mail program would make a link of | `TestInvitationLimits`, `TestLetter`, `TestPlainName` |
| Somebody leaves and comes back through an SSH key, or a password they know | The page lists the keys that they added, marked to go with them, and says which passwords to change | `TestPeople` |
| A project moves to another customer, and those who had it still get in | Roles are looked up for each call. Guests are removed, and open invitations to it cancelled. SSH keys stay, and the page says so | `TestMoveProject`; the browser test |

### Domains

| Threat | Mitigation | Test |
|---|---|---|
| A customer takes a name below another's domain, and with a wildcard in its DNS gets visitors, a certificate and cookies meant for them | Names below, above, or kept for a removed project of somebody else are refused, with a lock so that two cannot both be first. Names such as `co.uk` count as nobody's. Staff see whose the other is, and can allow it; that a customer says so counts for nothing | `TestDomainsBeside`, `TestDomainsOfRemovedProjects` |
| A customer adds a domain of somebody who is not here yet | Not prevented: nothing proves whose a domain is, and the first one gets it. Without the DNS leading here they get neither visitors nor a certificate. Staff can remove it | – (operational) |

### Back in by email

| Threat | Mitigation | Test |
|---|---|---|
| Somebody reads another's emails, and gets into their account with a link | Accepted for customers and guests, who can turn it off (ADR-0034, Q1). The link is valid 30 minutes and once, and a second email says that it was used, from where, and what to do. It never works for somebody who is on the staff, also if they joined it after the link was sent | `TestBackInByEmail`, `TestStaffGetNoLinks` |
| Asking for a link shows who has an account | The answer is the same for every address, and comes before the address is looked up, so its time says nothing either | `TestBackInByEmail` |
| Somebody is flooded with emails, or their link is made useless by asking for another | Three emails an hour for an account. A new link leaves the others as they are, until one is used. Whoever asks is limited by address, as with all public methods | `TestBackInByEmail` |
| An administrator, or whoever reads the database, takes a link from a job | The job has only the ID of the request. The link is made when the email is sent, and only its hash is stored | `TestBackInByEmail` |
| A customer's owner opens another customer's projects through somebody who is with both | They can only have a link sent to that person's own mailbox. If the other customer turned the way back in off, only its own owners, or the staff, can do even that | `TestSendRecovery` |

### Staff who look

| Threat | Mitigation | Test |
|---|---|---|
| Somebody of the staff uses a look at a customer's panel to change something under the customer's name, or in secret | A look has the rights of the role read-only, and every method that changes something is refused, whatever the staff role allows. Beginning, reason and end are audited, and the customer's owners read them | `TestLook`, which calls every method |
| Somebody thinks that they only look, and changes something as staff, as the look was over | A call that belongs to a look which is over is refused, and never answered as to staff. The browser then leaves the look | `TestLook`, `look.test.ts` |
| A customer, or another of the staff, uses a look's ID | It belongs to the session that began it, and to somebody who still has the role | `TestLook` |

### On the server

The [server checks](../testing.md) give two projects to two customers on Ubuntu 24.04 and AlmaLinux 9. Each customer tries the other's address and API, and the second project attacks the first: its files, PHP, databases, ports, secrets, containers and backups. A guest who is removed loses an open terminal within seconds, and phpMyAdmin within a minute.

They also have **a noisy neighbour of each kind**: a project with the plan *Small* that runs 32 busy programs, wants all the memory, copies itself without end, writes a big file and thousands of small ones, has 200 visitors on a slow page, asks both databases long questions, and floods another server with connections (`share.sh share-neighbours`). Beside each, a page of another project that reads both databases and saves a file must take at most twice its usual time, and 10 milliseconds. The report has the times.

## Known gaps (accepted for now)

- **A fair share is new.** Everything that a project uses of the server has a limit in its [plan](../admin/plans.md) but for many short questions to databases at once, and what databases have on the disk ([plans](../admin/plans.md#what-is-not-limited)). The server checks try one noisy neighbour at a time, on a small machine, and not many at once. So the guide says to let in only people whom one trusts.
- **Mail through a provider is open.** Whoever has an account with a mail provider can send spam through it from here. Then the provider's good name is at stake, and not this server's.
- **Abstract Unix sockets** of Linux have no owner that others would have to ask, and the kernel's program does not see them. A program that listens on one answers every project on the server. Few do: X servers, and some tools for developers.
- **What was connected before stays connected.** The kernel looks at the beginning of a connection. When the first customer's project comes to a server, a connection between two of the host's own projects goes on until one of them ends it.
- **A domain that led here only after somebody entered it counts as theirs.** Somebody can enter another's domain and wait until its owner has it lead here. The owner gets it back with a record in its DNS, and what was served until then was the other's.
- **Staff can do everything**, as before: they hold the servers. Looking is for seeing what a customer sees, not a limit on what staff can read. A member of the staff with a role in the console reads the same things there, without a reason.
- **A password that somebody knows** stays good after they are gone: of a database, of WordPress, of an app.
- **The audit log is the host's.** Customers cannot see yet who of their people did what.
- **The external audit has not been.** It comes before 1.0.
