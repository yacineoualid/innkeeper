# 0078. What happened lately: the audit log, in the customer's words

- **Status**: Accepted (2026-12-31). The owner has seen the screens and the rules, and said to build them as drawn.
- **Date**: 2026-12-31

## Context

*Who changed that?* is a question that customers ask their host. The [audit log](0009-identity-passkeys-and-sessions.md) knows the answer. Only the staff read it: it has all customers in it, in the words of the program, such as `hosting.site_cache_changed`, with addresses and with what the host does for itself.

The first page of the [new interface](../ui-plan.md) has the last things that happened in a project, and a page has them all. When a site breaks, what was changed shortly before is the best guess at the reason.

## Decision

1. **It is read from the audit log**, when somebody asks. Nothing is written twice, so nothing can be missing in one place and be there in the other.
2. **Each action is told, or left out by name.** `internal/lately` has the words for about 90 actions. The others about projects and customers stand in a list with the reason why nobody reads them there. A test fails if a new action is in neither.
3. **What is told**: what somebody changed, and when somebody of the host looked. What is left out: what runs well by itself, such as the copy of each night; what is about money, which is under *Bills*; and what changed nothing.
4. **An entry says which project and which customer it is about.** The database works that out as it is written, from what the entry is about. Both stand beside the entry and not in its hash, as they say nothing that it does not. Entries from before are given theirs by the migration.
5. **The customer is the one of that moment.** Whoever gets a project later does not read what its people did before.
6. **Who did it**, as the customer knows them: *You*; the names of their own people, also of those who have left; the name of their program; and for everybody else **the name of the house**. A customer does not read which person of the host it was. The page *People* has said who looked since [ADR-0034](0034-customers.md), and goes on to.
7. **Who reads what.** All people of a project read what happened in it. Who was invited, what somebody may do, and when the host looked, only owners read. That goes for whoever looks at the panel as the customer as well: they read what a member reads.
8. **What somebody does several times in a row is one line**: *Tom changed 14 files of shop*. It is one if it is by the same person, of the same kind, on the same day, and with less than two hours in between. Files are apart for each site.
9. **The way back stands beside it, while there is one.** For WordPress, that is the last change of a site, and the button leads to the site's page, which knows whether the copy is still there and says what would be lost. A site that was removed can come back for 30 days.
10. **It goes back 90 days**, as the list of who looked does. The log itself goes on.
11. **No address, neither of a browser nor of a visitor**, is in it.

## Consequences

- With a log of a million entries, 20,000 of them of one project, a page of 30 took 22 ms in the development container. Writing an entry takes half a millisecond, with what is worked out for it.
- Whoever adds an action to the log decides whether a customer reads of it. The tests of hosting, backups, moves and the guard check besides that each entry they write finds its project.
- The words are in English, as those of [what needs you](0076-what-needs-you.md) are. They become part of the panel's languages with P7.
- WordPress knows its plugins by names such as `contact-form-7`. The words make *Contact Form 7* of those that are known best, and of the others what one would guess. The drawing had the versions, too: the log does not have them.

## Alternatives considered

- **A list of its own, written beside the log.** It would be quicker to read, and each part of Innkeeper would have to think of both.
- **The log for customers, as it is.** It is written for whoever looks for a fault or an attack. Most people would close it at once.
- **The person of the host by name.** Some hosts sign their answers with a name, and others do not want their people to be written to at home. The house is right for both, and the page *People* and the log itself have the person.
