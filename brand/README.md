# Innkeeper logo kit

The Door: an inn's arched door whose keyhole is the "i" of Innkeeper. Welcome and security in one shape, with the light on inside.

## Which file do I use?

| Need | File |
|---|---|
| Website header, docs, slides (light background) | `svg/innkeeper-horizontal-color.svg` |
| Dark mode, terminal, dark slides | `svg/innkeeper-horizontal-on-dark.svg` |
| On Claret or a photo | `svg/innkeeper-horizontal-white.svg` |
| Narrow or square spaces | `svg/innkeeper-stacked-color.svg` (and `-on-dark`, `-white`) |
| Avatar, GitHub org, social profile | `png/innkeeper-symbol-app-icon-1024.png` |
| Browser tab, PWA, phone home screen | everything in `web-icons/` (paste `head-snippet.html` into your page head) |
| One colour only (stamp, engraving, fax) | the `-black.svg` or `-claret.svg` files |
| Word or PowerPoint documents | the matching file in `png/` |

Rules for size, spacing and colour are in `innkeeper-logo-usage-guide.pdf`.

## Colours

| Name | HEX | Pantone | Role |
|---|---|---|---|
| Claret | #76232F | 188 C | Primary, the door |
| Lamplight | #F1BE48 | 142 C | Accent, the light in the keyhole |
| Ink | #2D2926 | Black C | Wordmark and text |
| Linen | #FAF6EF | | Light backgrounds |

## Construction notes

- Symbol on a 256-unit grid: door 144 wide with a semicircular head (r 72); keyhole dot r 22; the stem opens by 8 units on each side, top to bottom.
- Clear space unit **k** = keyhole dot diameter (44 units on the master).
- `innkeeper-symbol-small.svg` is a separate drawing for 16 to 48 px (pixel-aligned, straight stem). The favicons use it.
- The white versions are drawn about 1 unit lighter, with a slightly larger keyhole. White on dark looks heavier than it is, and this makes up for it.
- Wordmark: DM Sans Bold (SIL Open Font License) with a custom keyhole "i", already converted to shapes. No live text, images or effects in any file.

## Still to do

- Run a professional trademark search for the name and the mark in your markets (Nice class 42) before launch. A reverse image search is a useful quick check too.
- CMYK values in the guide are approximate. For printed work, use the Pantone references and ask your printer for a proof.
- If a printer asks for PDF or EPS masters, open the SVG files in Illustrator, Inkscape or Affinity and save them in that format.
