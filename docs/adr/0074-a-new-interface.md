# 0074. A new interface: a show house, one lamp, and the pieces

- **Status**: Accepted (2026-12-31)
- **Date**: 2026-12-30

## Context

The first slice of the [plan of the new interface](../ui-plan.md). The owner chose the look from a [first design](https://claude.ai/artifact/WjJAayVombpUpargW7mPmF) (private to the owner). This decides how it gets into the code, and how we see that nothing is lost and that it became easier.

Some 60 pages change their place and their look in the next slices. Today, whoever wants to see one of them needs an installed server with projects, bills and tickets. The tests of the components run without a browser that draws, so they see neither contrast nor width. And the tests on real servers take more than an hour.

What was measured on 2026-12-30, with the real pages and made-up answers, in Chromium:

| | Today |
|---|---|
| Entries in the menu of a host | 23, or 24 with a language model. *Sales* opens 15 more |
| The page of a customer, for the staff | 4,781 pixels high on a computer, 6,355 on a phone |
| The page with a customer's two sites | 2,898 and 4,502 |
| Pages on which [axe](https://github.com/dequelabs/axe-core) finds nothing, in both themes, and that fit a phone of 360 pixels | 60 of 65 |

Four of the other five had buttons whose name for a screen reader is another one than the words on them. Whoever speaks to the computer says what they read, and nothing happens ([rule](https://www.w3.org/WAI/WCAG22/Understanding/label-in-name.html)). One page was 22 pixels too wide. They are mended with this.

**Ten things that people do often**, from their first page on, by the shortest way that there is:

| | Clicks | Fields | Pages |
|---|---|---|---|
| Put a new WordPress site online | 4 | 3 | 2 |
| Add a mailbox | 5 | 1 | 2 |
| Bring back yesterday's version of a site | 9 | 0 | 2 |
| Pay with another card | 2 | 0 | 2 |
| Go to the editor of a site | 3 | 0 | 2 |
| Ask for help | 3 | 2 | 2 |
| Answer whoever waits longest | 3 | 1 | 2 |
| Accept an order that waits | 3 | 0 | 2 |
| Find whose domain it is, and open their project | 2 | 1 | 2 |
| Take in a new customer with a project | 4 | 3 | 2 |
| **All ten** | **38** | **11** | **20** |

This counts what somebody does who knows the way. How long somebody looks for it, only people can show ([D8](../ui-plan.md#decisions)).

## Decision

### The show house

1. **The real pages, with answers that are made up.** `web/app/show/` starts the same app as an installation does, but its questions are answered in the browser: by a customer, *Annas Tulips*, and a host, *Nordlicht Hosting*. `make show` opens it.
2. **What nobody has made up is empty, and a change that nobody has made up is refused.** So every page is there, and none pretends to have done something. The answers keep to the API: a field that it does not have is an error.
3. **It is a build of its own**, and never a part of an installation.

### What is checked with it

4. **Every page, on every pull request**: nothing breaks, axe finds nothing in light and dark, contrast included, and nothing stands out on a phone of 360 pixels. That takes about a minute.
5. **The ten things**, with what each took on 2026-12-30 in `tasks.json`. None may take more. Whoever makes one shorter leaves the numbers as they are.
6. **`asks.txt` lists all 697 things that the pages can ask Innkeeper for.** A test compares it with the code. If one goes, it stands in the pull request as a line that was taken out. It finds them by their names, so it can miss one whose name is used for something else as well.
7. **Pictures of the core pages, before and after**, in both themes, on a computer and on a phone. Both are taken in the same run, from the pull request and from what it builds on, and lie side by side in its results. No pictures are kept in the repository: letters look a little different on each machine, and they would grow it with each change. The pictures fail nothing. They show the reviewer what changed.

### The look

8. **Colours keep their roles, and get new values**, in both themes as designed. The ground is a quiet grey instead of Linen, so that a page is not yellow all over before anything is lit. In the dark theme the main button is Claret with white letters, as in the light one.
9. **New roles**: behind the menu, for the entry that is open, for what is chosen, and for the empty part of a bar.
10. **The lamp has a role of its own**, instead of the *accent* of before, and is for one thing: somebody is needed here. What wore yellow for other reasons, such as *Later* in the menu, gets another colour. The lamp is the same for every host.
11. **A host's own colour** ([ADR-0067](0067-several-names.md)) goes on as it is: one colour, from which the others are worked out until each has its contrast, now against the new grounds, and with the soft one for what is chosen.
12. **Sizes**: text of 15 pixels instead of 14, three sizes of headings, rounder corners, and 44 pixels for what one touches on a phone. Tables and long lists stay dense.

### The pieces

13. Changed: buttons, fields, notices, badges, cards, meters, dialogs and menus. **New**: the head of a page, *What needs you*, a number with its story, a tile to choose, the door for people and firms, and a word for how something is. Each with its stories, and in both themes. The picture of a site comes with the page that shows it (slice 4).
14. **Every page takes them with this slice**, as all are built from the same package. Its order stays as it is until its own slice comes.
15. The prototype at `/prototypes/panel` goes once the customer's home is built (slice 4).

## Consequences

- A page can be looked at in seconds, on any computer, in every state that somebody makes up. Whoever builds a page adds its answers.
- Made-up answers are not a server. What Innkeeper does with a click is checked where it was before, on real systems. Those tests find buttons by their words, so they change with the pages.
- The answers are one more thing to keep up to date. TypeScript and the check of the fields say when the API has changed.
- The show house could stand on a web page one day, for whoever wants to look before they install.

## Alternatives considered

- **More stories in Storybook.** It shows pieces, and a page is more than its pieces. It stays for them.
- **A server with data for each look.** It is what we have. It takes minutes to start, and never looks the same twice.
- **Pictures in the repository that a check compares**, as is usual. They fail for a hair's breadth, and then somebody renews all of them without looking.
- **Counting on a real server.** The clicks are the same, and it would take an hour.
