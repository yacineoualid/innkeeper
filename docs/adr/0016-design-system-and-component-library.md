# 0016. Design system and component library

- **Status**: Accepted (2026-12-13)
- **Date**: 2026-12-13

## Context

ADR-0008 chose the web stack (Tailwind CSS, Radix UI primitives, Storybook) and planned a `ui` package "with the design system work". Plan §8.4 asks for three things in P0:

- design tokens, core components and page templates in Storybook;
- clickable prototypes of the setup wizard, the Customer panel home and the checkout;
- a UI "definition of done".

What exists today:

- The tokens are done: `@innkeeper/tokens` holds the colours, type and spacing from the brand kit, with contrast tests in both themes.
- The setup wizard is built for real (ADR-0014), so it needs no prototype.
- The components live inside the app, in `app/src/components/Form.tsx`, `Badge.tsx` and `AreaShell.tsx`. About 30 files use them. There is no dialog or menu yet, and each has hard keyboard and focus rules.

The Customer panel and the checkout are the screens customers see. The European Accessibility Act applies to them (WCAG 2.2 AA, plan §9). The plan also asks for right-to-left layouts from the start (§7.25).

## Decision

### 1. The package

- `web/packages/ui` is published in the workspace as `@innkeeper/ui`, under Apache-2.0 like the other packages, so themes and plugins can use it.
- It is TypeScript source with no build step. Everything is exported from `src/index.ts`. The app's Vite compiles the package, and the app's Tailwind scans it through `@source`.
- React is a peer dependency. The package knows nothing about the router, the API or the session.

### 2. What goes in, and what stays in the app

The package holds components that more than one area uses, or that need care to be accessible:

| Group | Components |
|---|---|
| Buttons | `Button` (primary, secondary, ghost, danger; small and medium), `PrimaryButton`, `buttonClasses` for links that look like buttons |
| Forms | `Field`, `TextArea`, `SelectField`, `Checkbox`, `ChoiceGroup` (radio cards), `SegmentedControl`, `Switch` |
| Feedback | `Notice`, `Badge`, `Spinner`, `Skeleton`, `SkeletonText`, `EmptyState` |
| Layout | `Card`, `Meter` |
| Overlays | `Dialog`, `Menu` and its items |

The app keeps anything that uses routes, the API or the session, such as the page frame (`AreaShell`), the user menu and the step-up prompt.

### 3. Rules for every component

- **Colours.** Use semantic roles only (`bg-surface`, `text-danger-fg` and so on), never hex values or scale steps. Danger is a separate red from the primary Claret. Colour is never the only signal:
  - a `Meter` always writes the numbers;
  - a `Notice` with a title shows an icon;
  - a selected radio card gets a ring as well as a colour.
- **Labels.** Every field has a visible label. Hints and errors are linked with `aria-describedby`, and an error sets `aria-invalid`.
- **Keyboard.** Use native elements first (button, input, select, radio). Use a Radix primitive only for patterns that need focus management:
  - a dialog traps focus, closes on Escape and returns focus to what opened it;
  - a menu moves with the arrow keys and supports typeahead.

  Each primitive is its own package (`@radix-ui/react-dialog`, `@radix-ui/react-dropdown-menu`), pinned exactly. There is no all-in-one kit.
- **Direction.** Use logical properties (`ms-`, `pe-`, `border-s-`, `text-start`) so layouts mirror for right-to-left languages. Where something must move, add an `rtl:` variant, as the switch thumb does. The app follows the same rule.
- **Motion.** Spinners and transitions stop under `prefers-reduced-motion`.
- **Text.** Components take their visible text from props. The few words a component writes itself ("Close", "of", "unlimited") become translatable when the i18n package arrives. Plan §10.1 lists that package next to `ui`; the choice of its library gets its own ADR.

### 4. Storybook

- Storybook 11 (`storybook`, `@storybook/react-vite`, `@storybook/addon-a11y`) is the catalogue.
  - Each component has stories for its states: empty, busy, disabled, with an error, and long text.
  - The `Templates/Pages` stories show page templates: an overview page and a form page.
- A toolbar switches between the light and dark themes. In the browser, the a11y addon runs axe on the open story.
- `make storybook` serves it on 127.0.0.1:6006 only. `make storybook-build` writes static files.
- CI builds Storybook in the web job, so a broken story fails the pull request.
- Telemetry is off. Component docs come from the stories' args, not from parsing types, so `react-docgen` is not needed.

### 5. Stories are tests

- Vitest loads every story file, renders each story with `composeStories`, and runs axe-core on it with the WCAG 2.0, 2.1 and 2.2 A and AA rules. Any violation fails `make test`.
- jsdom has no layout and no computed colours, so the colour-contrast rule is off there. Contrast is covered instead by the token tests (every role pair, both themes) and by the a11y addon in the browser.
- Behaviour tests use Testing Library: chosen and disabled radio choices, the menu from the keyboard, focus return from dialogs, the meter's values, and how a field's error is linked.

### 6. The UI definition of done

Every new screen or shared component meets these rules before it is merged:

1. It can be used with the keyboard alone, in a sensible order, with a visible focus ring.
2. It has empty, loading and error states.
3. It works on a phone-sized screen (360 px wide) without scrolling sideways.
4. It works in both themes.
5. Its text is ready for translation (once the i18n package exists) and its layout is ready for right-to-left.
6. axe passes: through the story tests for components, and through the page tests or a browser check for pages.
7. Someone has looked at it in a browser, in both themes and on a phone. The pull request says so.

### 7. Prototypes

- The Customer panel home (now at `/prototypes/panel`, since `/panel` is the real panel from P1) and `/store` (one-page checkout) are clickable prototypes on sample data. They do not call the API.
- Each shows a notice: "Prototype with sample data". The real screens replace them in P2 and P3.
- Their logic, such as prices and VAT by country, is sample code for the prototype, not the tax engine (§7.17). The tests keep the summary arithmetic honest.
- The prototypes use only `@innkeeper/ui` components, so every gap they find becomes a component, not a one-off.

### 8. Supply chain

- Storybook adds about 280 packages to the lockfile. All of them are development dependencies: nothing from Storybook reaches the app bundle or the binaries.
- The Radix packages and their small dependencies (focus scope, dismissable layer, popper) do ship in the app.
- pnpm runs no install scripts. esbuild, which Storybook needs, is listed under `allowBuilds` as not allowed. Its binary comes from its platform package, so the script is not needed.
- The same rules apply as for other dependencies: exact versions, and pnpm's one-day minimum age for new releases.

## Consequences

- One place for the primitives. The app imports them from `@innkeeper/ui`; its own copies are gone.
- Every component is checked by axe on every `make test`, and a missing label or a broken ARIA attribute fails CI.
- Storybook gives the owner, and later usability testers, a catalogue to review without running the control plane.
- jsdom misses layout and contrast problems. The browser check in the definition of done covers them until Playwright end-to-end tests exist (ADR-0008).
- More development dependencies mean more Dependabot pull requests and a larger supply chain for contributors, though not for users.
- The prototypes could be taken for finished features. The notice on each page and STATUS say what they are.

## Alternatives considered

- **shadcn/ui** (components copied into the repository): Tailwind and Radix as well, but with its own colour names and a generator CLI. Each component would still need restyling to our roles. Our set is small enough to write.
- **A full kit** (Radix Themes, MUI, Chakra, Mantine): each has its own styling system that fights the tokens, and larger bundles.
- **React Aria Components**: very good accessibility and built-in translation of its own strings. ADR-0008 already chose Radix, and the two primitives needed now are well covered there. React Aria stays an option if we need a date picker or a combobox Radix does not offer.
- **Ladle or Histoire** instead of Storybook: lighter, but without an a11y addon of the same quality. ADR-0008 named Storybook.
- **Story tests in a real browser** (Storybook's test runner or Vitest browser mode): these would also check contrast and layout, but need Chromium in CI and run slower. They can come with the Playwright end-to-end tests.
- **A native `<meter>`** for `Meter`: browsers style it differently and only partly, so `Meter` is a `div` with `role="meter"` and the matching ARIA values.
