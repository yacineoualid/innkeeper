# 0080. Find or do: one field for everything

- **Status**: Accepted (2026-12-31). The owner has seen the screens and the rules, and said to build them as drawn.
- **Date**: 2026-12-31

## Context

WHM has a field above its menu, and most hosts use nothing else: they type three letters of an account's name. cPanel has one that finds its own pages. Innkeeper had a field in some lists, each for itself. Whoever wanted the mailbox of a customer first had to know in which project it is.

The [plan of the interface](../ui-plan.md) wants one field for everything, on every page. A search that reaches everything is also the place where a mistake shows one customer the things of another.

## Decision

1. **The field is in the menu**, right below the name. It is there on every page, takes no room from any, and opens with Ctrl K, or ⌘ K on a Mac. On a phone it is the magnifier at the top.
2. **Two halves.** The pages of the panel and what one can do there, the browser knows itself: they are those of the menu that this person has, so they need no rule of their own, and they come at once. Everything else is asked of the server, with one method, `Find`.
3. **It opens a place, and does nothing.** *Let this address in again* leads to where one does it, and that place asks, as always. Enter is too quick a key for anything that cannot be undone.
4. **Whose things somebody finds is worked out first**, from who asks and never from what they type. Each query is told that, and looks at nothing else. So nothing has to be left out afterwards, and there is no moment at which it could be forgotten.

   | It finds | A customer | A guest of one project | A reseller's people, for their customers | The host's staff |
   |---|---|---|---|---|
   | Sites, domains, mailboxes, databases, apps, projects | Those of their projects | Those of the project | Those of their customers | All (`hosting.read`) |
   | Contracts of domains | Owners | No | No | `sales.read` |
   | Bills | Owners | No | Those of their own firm, with `billing.read` | Those of the host's firms, with `billing.read` |
   | Tickets | Those that they can read | Those that they asked themselves | Those asked of them | `support.read` |
   | Customers and their people | No | No | Theirs | All (`customers.read`, `people.read`) |
   | Servers, and addresses that Guard keeps out | No | No | No | `nodes.read` |

   Whoever looks at the panel as a customer finds what is in the projects, and neither bills nor tickets, as everywhere.
5. **It never says that there is more than one may see.** The answer is the same for what is not there and for what is somebody else's. A guest of a project is not found the way to it by the name of its customer either: they would learn by that whose it is.
6. **How words are compared.** Each word must be somewhere, in any order, without regard to capitals and accents: *cafe lum* finds Café Lumen. Whole words come first, then those that begin so, then the middle of a word, and last what something else led to, such as whose it is. The database makes both sides alike, with the same function, so they cannot differ.
7. **Words for a kind** count as such: *mailbox orders* finds the mailbox orders@. A customer who types *mail* finds their mailboxes. For the host, these would be thousands, so there it is a word like others.
8. **What is pasted is taken apart**: of `https://www.example.com/shop?id=1` the domain is looked for, and a domain with an umlaut as the DNS writes it. An address on the internet is looked for as a whole, and says whether Guard keeps it out.
9. **It does not guess at a wrong letter.** A wrong guess at the top, with Enter right after it, leads somewhere else than one meant.
10. **It looks at names and numbers, not into things**: not into files, emails, or what is written in a ticket. The list of tickets does that.
11. **What somebody types is in no log.** It goes in the body of a request, and never in an address. Errors are logged without it. The panel sent all questions that change nothing with GET before, so that their contents were in the address: a test for this decision showed that. It sends every call with POST now, also those of the lists that have a search of their own.
12. **It opens the form, not only the page.** Which one, and what is to be in it, goes along with the way there, in the browser's own memory of the page and in no address. The page takes it once: whoever comes back, or loads the page again, finds it as it is.
13. **What somebody opened lately, only their browser knows**, and forgets it when they sign out.
14. **There is no index.** Each search reads what there is now, so nothing is found that is gone, and nothing has to be kept in step. Bills are looked at by their number only if somebody typed a digit: there are more of them than of anything else, and nearly all that people type are names.

## Consequences

- With 2,000 customers, 6,000 sites, 10,000 domains, 20,000 mailboxes, 100,000 bills and 20,000 tickets, a search of the host's took 0.16 to 0.28 seconds in the development container, and one of a customer's 0.03. That is quick enough to answer while somebody types, with a short wait after the last letter. A host ten times as large would notice it. Then an index of trigrams is the next step, for which PostgreSQL needs an extension that AlmaLinux has in a package of its own.
- A part of a domain with an umlaut is not found: *müll* does not lead to `müller.example`, and *müller.example* does.
- Bills that came from WHMCS as papers are not found. They have no page of their own, and stand with their customer.
- A kind of thing that is new has to be added in `internal/find`, and a test fails if its query does not say whose things it looks at.
- Whoever adds a page or a form adds it to the list of what people can do (`web/app/src/lib/doings.ts`), with other words for it. Tests check that each entry leads to a page and to a card that there are.
- The field and all that it knows weigh 6 kB more for the first page, packed, and 10 kB that come once the page stands.
- The words for kinds are English. They become part of the panel's languages with P7.

## Alternatives considered

- **A table with everything in it that can be found**, kept in step by triggers. One quick query, and one more place that has the names of everybody, which each part of Innkeeper would have to keep right. A forgotten one shows what is gone, or what has changed hands.
- **Finding everything, and leaving out what somebody may not see.** That is how such faults are made. It also gives itself away, with lists that are too short.
- **The full-text search of PostgreSQL.** It finds words, and people type the beginnings and middles of names. The help pages use it.
- **The search in the browser**, with everything loaded before. It would be the quickest. Two thousand customers are too much for that, and it would hand out more than anybody looks for.
