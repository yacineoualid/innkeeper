# 0088. An update is tried on a copy first, and only what makes nothing worse goes to the live site

- **Status**: Accepted (2027-01-02), with the three questions decided as recommended
- **Date**: 2027-01-02

## Context

Most WordPress sites that somebody breaks into were not updated in time. And most people who do not update have a reason: an update broke their site once. Innkeeper's update makes a copy first and goes back if the home page does not work afterwards ([ADR-0027](0027-app-catalogue-and-wordpress.md)). But a shop whose home page works and whose checkout does not loses money for days until a customer writes.

The [plan of P6](../p6-plan.md#2-updates-that-are-tried-first-m) asks for updates that are made on a copy, looked at, and then made on the site. Since [ADR-0087](0087-a-copy-of-a-wordpress-site.md), a copy is there in half a minute and disturbs nobody. What is left to decide is what to look at, what counts as worse, and what to do then.

Tried on 2027-01-02 with a shop with WordPress, WooCommerce and 30,000 orders:

| What was tried | What came of it | Time, without the copying |
|---|---|---|
| WordPress 7.1 to 7.2, WooCommerce 11.2 to 11.4, Contact Form 7, Classic Editor, a theme | All good | 37 seconds |
| WooCommerce, Elementor, WPForms and Contact Form 7, over several versions | All good | 45 seconds |
| WooCommerce and two more, with a made-up plugin that does not get on with the new WooCommerce at the checkout | The checkout answers 500 with WooCommerce 11.4. The other two are good | 71 seconds |

## Decision

1. **An update is made on a copy first**, which Innkeeper makes for it and takes away afterwards. The live site works as always meanwhile. The copy is that of ADR-0087: it sends no mail and charges nobody. Nobody sees it in the list of sites, and it counts neither as a site nor as a database of the plan. Its files take room while it is there, as they cannot do otherwise.
2. **WordPress itself says which pages matter**: the home page, the shop, what is sold most, the basket and the checkout with something in the basket, the account, pages with a form, what the menus lead to, and what somebody worked on last. And the dashboard and the list of plugins, as an administrator. That is up to 22 pages. People can name up to ten more.
3. **The server looks at them as the edge would**, before and after, twice each time. What differs between two looks without any change, such as what else one could buy, says nothing.
4. **These things are worse:**
   - A page fails, is empty, or leads somewhere else.
   - PHP complains on it.
   - It shows a shortcode such as `[contact-form-7]` in place of what belongs there.
   - Something that one could fill in or press is gone.
   - The shop offers a way to pay no longer.
   - The server does not have one of its styles or scripts, or it has no style any more.
   - It has no title, or two fifths of its text and more are gone.

   In the dashboard, only the first two count. Plugins put news of themselves there.
5. **If something is worse, Innkeeper finds out which update it is.** It goes back on the copy and tries each half, then halves of the half, until it is one alone. What is good stays in, and the next ones come on top. So with thirty updates and one bad one, it takes about ten rounds and not thirty.
6. **The live site gets what was good, in the version that was tried.** If a maker has published another one in the meantime, that one waits. The update is made as always: the site is kept before, for seven days. Besides the home page, the pages from the copy are looked at, too. If one of them works no longer, all of it goes back by itself. On the live site, only *works no longer* counts: what else is different may be what somebody has written just now.
7. **What was worse stays out, and is told**: which update, which page, and what. Innkeeper tries it again once there is a newer version of it, or when somebody asks. Somebody can also make it all the same.
8. **By itself at night, for whoever wants it** (question 1). Between one and five in the morning by the host's clock, each server takes one site after the other. Whoever looks after the sites gets one email in the morning about all of them, and only if something was done or is waiting.
9. **Translations are not tried.** They come with the update of the live site.

What we cannot see: whether a page *looks* right. The server has no browser, and a picture would only say that something is different. A style that is there and wrong is not found, nor is a script that fails in the visitor's browser. The guide says so.

## Questions for the owner (decided as recommended, 2027-01-02)

1. **Who has it done by itself at night?** (a) Whoever turns it on for a site. The panel offers it after the first time that somebody has tried updates by hand. (b) All new WordPress sites, until somebody turns it off. — **(a)** for now. It changes people's sites while they sleep. Once it has done so for some months without harm, (b) is the better one, as most people never turn anything on.
2. **If one of five updates makes something worse, what about the other four?** (a) They go to the live site. (b) Nothing does. — **(a)**. The other four may close a hole. And each was looked at together with those that went in before it.
3. **What does the button *Update all* do?** (a) It tries first. *Update without trying* is there for whoever is in a hurry, or has no room for a copy. (b) It updates at once as today, and trying is the other button. — **(a)**. It takes a minute or two instead of some seconds, and the person can go on with something else.

## Consequences

- The agent has one more kind of job, which only runs in a copy, and a package that looks at pages (`internal/agent/pagelook`). It reads pages with the reader of the comparison between servers ([ADR-0064](0064-the-switch.md)), which was made for hostile ones.
- While updates are tried, the server keeps some text of those pages and the cookies of the copy's administrator, for root alone. Both are gone with the copy.
- A project that is more than half full has no room for a copy. Then the panel says how much is missing, and the update can be made without trying.
- Slice 3 of P6, holes that are known, uses the same way for updates that cannot wait.
- Jobs of a copy rest. So what WooCommerce does in the background after an update is not tried.

## Alternatives considered

- **Comparing pictures of the pages**, as others do. It needs a browser on each server, of some 400 MB of memory while it runs, which opens the pages of strangers. And each slider and each date makes another picture. We can add it where a host wants it. What costs money, that one cannot order, is not in a picture either.
- **Updating the live site and looking at more pages there.** It needs no copy. But visitors meet the broken checkout for the minute until it is found, and orders of that minute are lost when it goes back.
- **Bringing the files from the copy to the live site** (ADR-0087), in place of updating there. It would be exactly what was tried. But WordPress's own way tells all plugins that something was updated, and they tidy up after it. So we ask for the same version instead.
- **Trying each update alone.** It is simpler to explain, and takes ten times as long. Nearly always, all of them are good.
- **Asking a language model whether the page is still right.** It costs money for each page, sends the customers' pages to somebody, and would be wrong now and then without a reason.
