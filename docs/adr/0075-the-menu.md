# 0075. The menu: groups, tabs, and the project of a customer

- **Status**: Accepted (2026-12-31)
- **Date**: 2026-12-31

## Context

The second slice of the [plan of the new interface](../ui-plan.md). The menu of a host had 23 entries in one column (24 with a language model), without order, and *Sales* opened 15 more in a row that did not fit the page. A customer's menu had the word *Projects* on top, and what they came for was two clicks away: first the project, then its section. On a phone, either menu was a row to be pushed sideways.

The owner has seen the new menu [as it was drawn](https://claude.ai/artifact/WjJAayVombpUpargW7mPmF) (private to the owner). It has 14 entries for a host. There are more pages than that, and all of them have to stay.

## Decision

1. **Groups by what one does**, with an icon for each entry: *Customers*, *Money*, *Support*, *Servers*. What is needed each day is on top, and *Settings* is last.
2. **Pages that belong together are one entry with tabs.** *Bills* has Bills, Payments, Not paid and Renewals. *Settings* has what one opens once a month: staff, brands, programs, the audit log and jobs. Abuse reports are beside the tickets, as both are answered. So a host has 16 entries, or 17 with a language model, for 40 pages. All of them are in sight in a window that is 900 pixels high (measured in Chromium).
3. **An entry of which one page is left has the name of that page.** Who may see what has not changed. Somebody of the support does not read *Settings* where they have *Jobs*.
4. **A single thing has no tabs above it**, such as one ticket or one bill. It has a way back.
5. **All addresses stay.** Emails, bookmarks and guides lead to them. *Sales* is no entry any more, and its 15 parts have the addresses that they had.
6. **A customer's menu is that of their project**, and below it is what belongs to their account. Whoever has one project is led to it from `/panel`. They see its name, and no word of projects. If they have a place for another one, the name opens a menu with *New project*.
7. **Whoever has several projects changes between them at the top**, where each says of which customer it is. Which one it was stays for that tab of the browser, so that somebody's bills do not take it away. `/panel` has the list.
8. **The staff keep the menu of the console when they open a project**, with its sections above the page. They look into many projects, and a menu that changes each time would lose them. When they look *as* a customer, they have that customer's menu.
9. **A reseller's people** have what is theirs, in the same groups. Whoever works for several changes at the top. Before they begin to sell, *Money* has one entry, on which they begin.
10. **On a phone, four entries are at the bottom**: for a customer Home, Sites, Email and Help, for a host Overview, Bills, Tickets and Servers. If somebody may not see one of them, the next one from the menu takes its place. The rest is behind *More*. At the top is where one is.
11. **The page stays the same one when a window gets narrow or a phone is turned.** Nobody loses what they have typed.

What the drawing had and is not there yet: the search on a phone comes with slice 5, and the name of the host above the console's menu had nothing to open, so it was left out.

## Consequences

- The [ten things](0074-a-new-interface.md) take 33 clicks and 15 pages, after 38 and 20. No page was redrawn for that.
- The menu has two rules more than before: which entry an address belongs to, and which four a phone has. Both have tests, and one test goes through all parts of the sales.
- Guides and error messages said *Sales → Seller* in more than 90 places. They say *Seller and taxes* now. [One guide](../admin/the-menu.md) has the whole menu.
- Some pages have a title twice, such as *Bills* above a card called *Bills*. That goes when their own slices redraw them.
- The tests on real servers go through the menu by its words, so they changed with it.

## Alternatives considered

- **Entries that open and close**, with their pages below them. What is closed is not in sight, and what is open pushes the rest away.
- **A second menu beside the first**, as large hosting panels have it. It takes the width that lists need.
- **The menu of the project for the staff, too.** See 8.
- **All of a customer's projects in the menu.** It is good for two, and not for twenty.
- **A button for the menu on a phone**, with nothing in sight. In a [study of 2016](https://www.nngroup.com/articles/hamburger-menus/) with 179 people, 86% used a menu that was partly in sight on a phone, and 57% one that was hidden.
