# Design system

Innkeeper's screens are built from one set of components, so they look and behave alike in the Admin console, the Customer panel and the storefront. This guide is for people who build those screens. The decisions behind it are in [ADR-0016](adr/0016-design-system-and-component-library.md), and those of the look in [ADR-0074](adr/0074-a-new-interface.md).

## The parts

| Part | Where | What |
|---|---|---|
| Design tokens | `web/packages/tokens` | Colours, sizes of text and corners, from the brand kit and the design, as CSS custom properties and Tailwind theme values. Edit `src/*.ts`, then run `make generate`. |
| Components | `web/packages/ui` (`@innkeeper/ui`) | Buttons, form fields, notices, badges, cards, meters, dialogs and menus. |
| Catalogue | Storybook, in `web/packages/ui` | Every component in every state, page templates, light and dark themes, and an accessibility check. |
| Show house | `web/app/show` | All pages, as they are, with made-up answers ([guide](testing.md#the-show-house)). Look at a page there, in both themes, before you call it done. |
| Prototype | `/prototypes/panel`, with `make dev-web` | The Customer panel home, on sample data. |

## Storybook

```bash
make storybook
```

This serves the catalogue at http://127.0.0.1:6006. Use the theme button in the toolbar to switch between light and dark. The **Accessibility** panel runs axe on the open story, including colour contrast. `make storybook-build` writes a static copy into `web/packages/ui/dist/storybook/`, and CI builds it on every pull request.

## Components

Import them from `@innkeeper/ui`:

```tsx
import { Button, Card, Field, Notice } from "@innkeeper/ui";
```

| Group | Components | Use for |
|---|---|---|
| Buttons | `Button`, `PrimaryButton`, `buttonClasses` | `PrimaryButton` submits a form. `Button` has the variants primary, secondary, ghost and danger. `buttonClasses` makes a link look like a button. |
| Forms | `Field`, `TextArea`, `SelectField`, `Checkbox`, `ChoiceGroup`, `SegmentedControl`, `Switch` | Every field has a label, an optional hint and an optional error. Give a field an `id` when an error summary links to it. `ChoiceGroup` draws radios as cards, or as large tiles with icons; `SegmentedControl` is for two to four short options; `Switch` is for settings that apply at once. |
| Feedback | `Notice`, `Badge`, `Spinner`, `Skeleton`, `SkeletonText`, `EmptyState` | A danger notice is announced at once; the others are announced politely. With a title, a notice shows an icon. A badge is a word for how something is. |
| Pages | `PageHead`, `NeedsYou`, `NeedsLater`, `NothingNeeded`, `BigNumber`, `Door` | `PageHead` says what a page is about, and has its one or two buttons. `NeedsYou` lists what waits for a person, each with the button that settles it. `NeedsLater` has what can wait a little, with a small lamp at each, and `NothingNeeded` stands there if there is nothing. `BigNumber` is one number with its story. `Door` stands beside the name of a customer, a project or a firm. |
| Being made | `LitDoor`, `Steps`, `Progress`, `DropZone`, `OnLamp`, `lampButton` | What one sees while something is made ([guide](admin/adding-a-site.md)). A step is done once the server says so, and never because some seconds went by. `Progress` is for what can be counted, such as an upload. `OnLamp` is the yellow box for the one thing that only the person can do. A `DropZone` has buttons in it that do the same by keyboard |
| Find or do | `Finder`, `FinderField` | One field for everything ([guide](admin/find-or-do.md)). The focus stays in the field, and the arrow keys choose. Each line is a link, so that it can be opened in a new tab. What is found, and what comes of it, is up to whoever uses it: the list of what people can do is in `web/app/src/lib/doings.ts`. A new page or form that people look for gets a line there, with the other words that they have for it. |
| Lists and what is in them | `Things` with `Thing` and `thingLink`, `Used`, `Checks`, `Facts`, `Columns`, `Aside`, `More` with `moreRow`, `Days` | A page begins with what one has: `Things`, a `Thing` for each. The whole line leads to it, by the link in its title; what people do with it most is the one button on it. What is said beside the name is a small picture such as `Used`, or `words`. It opens in an `Aside`, at the side of the list, which on a phone is a page of its own. `Checks` say how each thing is that was looked at, by a sign and in words. `Columns` have the page's subject and, beside it, what belongs to it. `Days` is a row of days of which one is chosen, such as those of which there are backups. |
| At a glance | `Trend`, `Bars`, `Nights`, `DarkDoor`, `Settings` with `Setting` and `settingClasses`, `tileClasses` | `Trend` is a line without axes beside the number that it is about. `Bars` are columns by the day, week or month, of which the last is not over: only the first, the largest and the last have their number on them, and a hidden table has them all. `Nights` are the last nights, with a check in each that has a copy. `DarkDoor` stands for what nobody can get to now. `Settings` lists settings with what holds now, each a link to a page of its own. |
| What was set, and what comes | `Rules` with `Rule`, `Timeline`, `PaperSheet` | `Rules` are what was set up once: each says what holds in a sentence, with its own button or switch to change it. No form is open that nobody asked for. `Timeline` is for what comes by itself, each on its day, such as what follows if a bill is not paid; `Steps` are for what somebody is waiting for. With `across`, the steps stand beside each other where there is room. `PaperSheet` is paper: it has `data-paper`, which gives all roles of colour in it the values of the light theme |
| How much, and of what | `Shares`, `ColumnChart` | `Shares` is a list of parts with a bar for each, the most first: what each product brings, or what is late and by how much. The size is always in words, too. `ColumnChart` is for months. With `toNow`, the last column is how it is now and stands out, the others lead to it, and only the two ends have their values written |
| Layout | `Card`, `Meter` | A card is a page section with a title, an optional description and actions. A meter shows use against an allowance and turns yellow, then red, near the limit. |
| Handing on | `ShownOnce`, `CopyButton`, `QrCode` | What somebody gets and passes on. `ShownOnce` is for a password that nobody sees again. `CopyButton` says for a moment that it did. `QrCode` is dark on white in both themes, for a camera, with the same address as a link beside it: whoever holds the phone cannot point it at itself |
| Overlays | `Dialog`, `DialogClose`, `Sheet`, `Menu` and its items, `Kept` | A dialog keeps focus inside, closes with Escape, and gives the focus back to its trigger, or to what had it before. With `keep`, a click beside it does not close it: for one with something in it that was typed, or is seen only once. A sheet is a dialog that comes up from the bottom of a phone. A menu opens from a button and moves with the arrow keys. What is kept while somebody looks elsewhere, such as the sections of a project, is in `Kept`: a window that was opened there closes once it is out of sight. |

Components that need the router, the API or the session stay in the app (`web/app/src/components`).

## Rules

- **The lamp is lit only where somebody is needed.** The role `lamp` is for what waits for a person, and for nothing else: `NeedsYou`, a badge such as *Waits for you*, a number in the menu, a meter near its limit. *Paused* or *Off* is a state, and `warning` or `neutral`. A page on which nothing waits has no yellow. The lamp is the same for every host, whatever colour they choose.
- **One main button on a page**, and the red ones are quiet until they stand in a dialog.
- **Colours by role.** Use roles such as `bg-surface`, `text-fg-muted`, `bg-primary` or `text-danger-fg`, never hex values or scale steps. Danger is a brighter red than the primary Claret, so "Save" and "Delete" never look alike.
- **Never colour alone.** Add text or an icon too: a meter writes its numbers, a notice with a title has an icon, and a badge has a word.
- **Labels.** Every control has a visible label, or an `aria-label` when it is an icon button.
- **Keyboard.** Everything works with the keyboard alone, with a visible focus ring. When a dialog closes, focus goes back to what opened it. If that is gone, it goes to the page heading. Whoever goes to another page is taken to its heading, too, and the title of the page says where they are.
- **Headings.** A piece that can stand anywhere has `Heading`, and not `h2` or `h3`: it takes the level that belongs there. `Card` puts what is in it one level below its title, and so does `Under` for what stands under a heading of your own.
- **Words that stand apart are heard apart.** `<span>Paid</span><span>€12.00</span>` in a row looks right, and some screen readers say "Paid€12.00". `{" "}` between them does not help: in a row, the browser drops it. A rule in `web/app/src/styles.css` puts a space of no size after each `span` in a row, in a grid or on a line of its own. So put words into a `span` there, and not bare beside one. `make show-check` finds what is left.
- **Errors.** Say what happened and what to do. On a form, list the problems at the top with links to the fields, and clear each one as soon as it is fixed.
- **Direction.** Use logical classes (`ms-`, `pe-`, `border-s-`, `text-start`), not left and right, so pages mirror for right-to-left languages.
- **Motion.** Use `motion-reduce:` to stop animations for people who ask for less motion.

## Definition of done for screens

A new screen or component is done when:

1. it works with the keyboard alone;
2. it has empty, loading and error states;
3. it works on a 360 px wide screen without sideways scrolling;
4. it works in both themes;
5. its layout is ready for right-to-left, and its text for translation once that arrives;
6. axe finds no problems (the story tests check every story; page tests use `expectAccessible()`);
7. someone has looked at it in the [show house](testing.md#the-show-house), in both themes and on a phone, and `make show-check` passes.

## Adding a component

1. Write it in `web/packages/ui/src/`, with an `Apache-2.0` licence header, and export it from `src/index.ts`.
2. Add stories for its states in a `*.stories.tsx` file. Each story is also a test: it must render, and axe must find no WCAG 2.2 A or AA problem in it.
3. Add behaviour tests to `src/components.test.tsx` for anything axe cannot see, such as keyboard use or focus.
4. Run `make lint test`, then look at it with `make storybook` in both themes.

## The prototype

`/prototypes/panel` shows how the Customer panel home could work. It is there with `make dev-web` only: an installation answers that there is no such page. It uses made-up data and says so at the top. Nothing is saved and nothing is sent to the API. It has:

- a service switcher;
- what needs attention, each item with its fix;
- site health, usage meters, invoices with a payment dialog, tickets and next steps;
- a "Show the page for" control that switches to a new customer, the loading state and the error state.

The checkout that was next to it has become [the shop](admin/shop.md).
