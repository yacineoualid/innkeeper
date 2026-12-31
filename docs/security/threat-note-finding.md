# Threat note: the field that finds everything

**Date**: 2026-12-31. **Covers**: what the field *Find or do* asks of the server ([ADR-0080](../adr/0080-find-or-do.md); `internal/find`, `internal/store/queries/find.sql`). Who somebody is, and what their role lets them do, is in the notes on [customers](threat-note-customers.md) and [resellers](threat-note-resellers.md). It is listed for the external security audit.

## Assets

- **The names of all customers**, their people, domains and mailboxes. A competitor would pay for the list.
- **What they pay, and what they asked.**
- **Which addresses are the host's**, its servers, and whom Guard keeps out.
- **What somebody looks for.** It says what they are busy with, and now and then it is a password that went into the wrong field.

Who attacks: a customer who is curious about others, a guest of a project who wants to know whose it is, a reseller who looks for the customers of the host, somebody of the staff who looks for what their role does not have, and whoever reads the logs.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| A customer finds what belongs to another one | Whose things somebody may find is worked out from who asks, before the words are looked at. Each query is told that and reads nothing else, so nothing has to be left out afterwards | `TestWhoFindsWhat` has 15 people look for everything |
| A new kind of thing is added, and its query forgets whose it is | A test reads the queries, and fails for one that does not say it | `TestQueriesSayWhose` |
| The answer gives away that there is something: *no access*, a count, a list that is too short | There is one answer for what is not there and for what is somebody else's: nothing, and not even that there would be more | `TestNobodyLearnsMore` |
| A guest of a project finds out whose it is, by trying names | The name of a customer leads to their things only for those who may know it. For a guest, nothing in the answer names the customer either | `TestNobodyLearnsMore` |
| Somebody names a customer or a reseller in the request who is not theirs | Both are checked before anything is read. The error is the one for something that does not exist | `TestNobodyLearnsMore` |
| A reseller reads of the host's customers, or of those of another reseller; the host reads what a reseller sells | A reseller's people find what their own customers have, and bills of their own firm. The staff find bills of the host's firms only | `TestWhoFindsWhat`, `TestInside` |
| Somebody of the staff finds what their role does not have, such as bills or tickets | Each kind asks for the permission that its own page asks for. The numbers within a customer do, too | `TestWhoFindsWhat`, `TestInside` |
| Whoever looks at a customer's panel finds more than that customer sees | They find what is in the projects, and neither bills nor tickets, and cannot name a reseller | `TestWhoFindsWhat`, `TestNobodyLearnsMore` |
| Words break out of the query, or are a pattern that takes for ever | They are parameters. The signs of a pattern mean themselves. 200 letters and eight words count at most, and a search is given up after 5 seconds | `TestSigns` |
| Many searches at once keep the database busy | A customer's search reads what is theirs and takes 0.03 seconds with 2,000 customers here. The [limit for each person](threat-note-customers.md) counts for it as for all calls. The browser waits for a pause before it asks, and gives up what it asked before | measured, see the ADR |
| The logs have what people look for | The panel sends every call with POST, so the words are in the body of a request, and never in an address. An error is logged without them. What goes along to a form, such as the name of a new mailbox, is in no address either | `TestInNoLog`, `FindOrDo.test.tsx`, `finder.spec.ts` |
| Somebody else at the same computer reads what was opened before | The browser alone keeps the last few, for the person who is signed in, and forgets them when they sign out and after two weeks. For whoever looks at a customer's panel it keeps nothing | `finds.test.ts`, `finder.spec.ts` |
| Enter does something that nobody meant | It opens a place, and never does anything. What changes something asks there, with a passkey where that is so now | `doings.test.ts`, `finder.spec.ts` |

## Known gaps (accepted for now)

- **How long a search takes** depends a little on how much there is here. It says nothing of names, as what is somebody else's is left out before any word is compared, but it hints at how large the host is.
- **A program could look for one name after the other** with a session of the staff. They see all customers anyway, on the page that lists them.
- **The control plane also takes the words in an address**, as for every method that changes nothing. Our own pages never send them so. Whoever writes a program of their own can, and then the logs of what stands in between may have them.
