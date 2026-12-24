# Design system

Innkeeper's screens are built from one set of components, so they look and behave alike in the Admin console, the Customer panel and the storefront. This guide is for people who build those screens. The decisions behind it are in [ADR-0016](adr/0016-design-system-and-component-library.md).

## The parts

| Part | Where | What |
|---|---|---|
| Design tokens | `web/packages/tokens` | Colours, type, spacing, radius and shadows from the brand kit, as CSS custom properties and Tailwind theme values. Edit `src/*.ts`, then run `make generate`. |
| Components | `web/packages/ui` (`@innkeeper/ui`) | Buttons, form fields, notices, badges, cards, meters, dialogs and menus. |
| Catalogue | Storybook, in `web/packages/ui` | Every component in every state, page templates, light and dark themes, and an accessibility check. |
| Prototypes | `/prototypes/panel` and `/store`, with `make dev-web` | The Customer panel home and the one-page checkout, on sample data. |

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
| Forms | `Field`, `TextArea`, `SelectField`, `Checkbox`, `ChoiceGroup`, `SegmentedControl`, `Switch` | Every field has a label, an optional hint and an optional error. Give a field an `id` when an error summary links to it. `ChoiceGroup` draws radios as cards; `SegmentedControl` is for two to four short options; `Switch` is for settings that apply at once. |
| Feedback | `Notice`, `Badge`, `Spinner`, `Skeleton`, `SkeletonText`, `EmptyState` | A danger notice is announced at once; the others are announced politely. With a title, a notice shows an icon. |
| Layout | `Card`, `Meter` | A card is a page section with a title, an optional description and actions. A meter shows use against an allowance and turns amber, then red, near the limit. |
| Overlays | `Dialog`, `DialogClose`, `Menu` and its items | A dialog keeps focus inside, closes with Escape and returns focus. A menu opens from a button and moves with the arrow keys. |

Components that need the router, the API or the session stay in the app (`web/app/src/components`).

## Rules

- **Colours by role.** Use roles such as `bg-surface`, `text-fg-muted`, `bg-primary` or `text-danger-fg`, never hex values or scale steps. Danger is a brighter red than the primary Claret, so "Save" and "Delete" never look alike.
- **Never colour alone.** Add text or an icon too: a meter writes its numbers, a notice with a title has an icon, and a badge has a word.
- **Labels.** Every control has a visible label, or an `aria-label` when it is an icon button.
- **Keyboard.** Everything works with the keyboard alone, with a visible focus ring. When a dialog closes, focus goes back to what opened it. If that is gone, it goes to the page heading.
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
7. someone has looked at it in a browser, in both themes and on a phone.

## Adding a component

1. Write it in `web/packages/ui/src/`, with an `Apache-2.0` licence header, and export it from `src/index.ts`.
2. Add stories for its states in a `*.stories.tsx` file. Each story is also a test: it must render, and axe must find no WCAG 2.2 A or AA problem in it.
3. Add behaviour tests to `src/components.test.tsx` for anything axe cannot see, such as keyboard use or focus.
4. Run `make lint test`, then look at it with `make storybook` in both themes.

## The prototypes

`/prototypes/panel` and `/store` show how the Customer panel home and the checkout will work. They are there with `make dev-web` only: an installation answers that there is no such page. Both use made-up data and say so at the top. Nothing is saved and nothing is sent to the API.

- **Customer panel home:**
  - a service switcher;
  - what needs attention, each item with its fix;
  - site health, usage meters, invoices with a payment dialog, tickets and next steps;
  - a "Show the page for" control that switches to a new customer, the loading state and the error state.
- **Checkout:**
  - plan and billing period;
  - domain search with sample availability;
  - add-ons, the account with a passkey, billing details and payment;
  - a summary that updates as you choose, with VAT for the buyer's country and the reverse charge for businesses;
  - then the "Your site is being prepared" screen. Try the coupon `WELCOME10`.

The prices, tax rates and VAT rules in `web/app/src/lib/checkout.ts` are sample values, not the tax engine. The real screens replace the prototypes in milestones P2 and P3.
