// SPDX-License-Identifier: Apache-2.0

/**
 * The four brand colours from the logo kit (brand/README.md).
 */
export const brand = {
  claret: "#76232F",
  lamplight: "#F1BE48",
  ink: "#2D2926",
  linen: "#FAF6EF",
} as const;

export type Step = 50 | 100 | 200 | 300 | 400 | 500 | 600 | 700 | 800 | 900 | 950;
export type Scale = Readonly<Record<Step, string>>;

/**
 * Colour scales derived from the brand colours in OKLCH: each scale keeps the
 * brand hue and steps lightness evenly; the brand value itself sits at the
 * step whose lightness matches it (claret 800, lamplight 300, ink 900,
 * linen 50).
 *
 * `red` (danger) is deliberately brighter and more orange than claret, so
 * "Delete" never looks like "Save" (plan §8.1).
 */
export const palette = {
  claret: {
    50: "#FFF4F4",
    100: "#FFE6E7",
    200: "#FECACC",
    300: "#ECACAF",
    400: "#D88A8E",
    500: "#C3686F",
    600: "#AF4B55",
    700: "#8E3A43",
    800: "#76232F",
    900: "#571F25",
    950: "#3D1217",
  },
  lamplight: {
    50: "#FFF6E4",
    100: "#FFEBC1",
    200: "#F0D69F",
    300: "#F1BE48",
    400: "#C79C38",
    500: "#AB8001",
    600: "#8E6A02",
    700: "#725401",
    800: "#5A4200",
    900: "#443100",
    950: "#2E2000",
  },
  neutral: {
    50: "#FAF6EF",
    100: "#EFECEA",
    200: "#DCD8D5",
    300: "#C3BEBA",
    400: "#A8A29D",
    500: "#8D8681",
    600: "#766E68",
    700: "#5F5853",
    800: "#4B4541",
    900: "#2D2926",
    950: "#25221F",
  },
  red: {
    50: "#FEF4F2",
    100: "#FFE6E3",
    200: "#FFCBC3",
    300: "#FFA397",
    400: "#FD7062",
    500: "#EC3F35",
    600: "#D3010E",
    700: "#AA0209",
    800: "#880105",
    900: "#680003",
    950: "#490001",
  },
  green: {
    50: "#E5FFE9",
    100: "#D4F8DA",
    200: "#B8E7C1",
    300: "#94D1A0",
    400: "#6AB87C",
    500: "#3A9F58",
    600: "#01873D",
    700: "#026C2F",
    800: "#015624",
    900: "#004019",
    950: "#002C0F",
  },
  amber: {
    50: "#FFF5ED",
    100: "#FFE8D7",
    200: "#FFCEA8",
    300: "#EFB07D",
    400: "#DC8F4B",
    500: "#C66E03",
    600: "#A55B00",
    700: "#844800",
    800: "#6A3800",
    900: "#4F2901",
    950: "#371A00",
  },
  blue: {
    50: "#F2F7FE",
    100: "#E2EEFE",
    200: "#C1DCFF",
    300: "#93C3FF",
    400: "#62A5FA",
    500: "#3287EC",
    600: "#026ED4",
    700: "#0157AB",
    800: "#014589",
    900: "#003368",
    950: "#002249",
  },
} as const satisfies Record<string, Scale>;

export type ScaleName = keyof typeof palette;
