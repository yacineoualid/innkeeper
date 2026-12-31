// SPDX-License-Identifier: Apache-2.0

import { brand, palette } from "./palette.ts";

const { claret, lamplight, blue } = palette;

/**
 * Semantic colour roles. Components use these, never raw scale values, so
 * light and dark themes (and, later, host branding) only change this map.
 */
export interface Theme {
  /** Page background. */
  canvas: string;
  /** Behind the menu. */
  side: string;
  /** The entry of the menu that is open. */
  open: string;
  /** Cards, panels and inputs. */
  surface: string;
  /** Menus, popovers and dialogs. */
  raised: string;
  /** Body text. */
  fg: string;
  /** Secondary text; still meets AA contrast. */
  "fg-muted": string;
  /** Dividers and card borders. */
  line: string;
  /** Input and control borders (3:1 against surfaces). */
  "line-strong": string;
  /** The empty part of a bar, and what lies under joined buttons. */
  track: string;
  /** Primary buttons and active navigation. */
  primary: string;
  "primary-hover": string;
  "on-primary": string;
  /** Links and primary-coloured text. */
  "primary-fg": string;
  /** Behind what is chosen, with ordinary text or primary-fg on it. */
  "primary-soft": string;
  /**
   * Somebody is needed here: for that alone (ADR-0074), always with on-lamp text, and the same for
   * every host.
   */
  lamp: string;
  "on-lamp": string;
  /** Focus rings. */
  focus: string;
  danger: string;
  "danger-hover": string;
  "on-danger": string;
  "danger-fg": string;
  "danger-soft": string;
  success: string;
  "on-success": string;
  "success-fg": string;
  "success-soft": string;
  warning: string;
  "on-warning": string;
  "warning-fg": string;
  "warning-soft": string;
  info: string;
  "on-info": string;
  "info-fg": string;
  "info-soft": string;
  /**
   * Lines and areas of charts, for the first, second and third series: always
   * in this order, and told apart by people who see fewer colours too. Not for
   * text, and not for good or bad.
   */
  "chart-1": string;
  "chart-2": string;
  "chart-3": string;
  /** Columns that are over, beside the one that goes on: a table has the same numbers, so they may be faint. */
  "chart-quiet": string;
}

export type Role = keyof Theme;

export const light: Theme = {
  canvas: "#F6F5F4",
  side: "#EEECEA",
  open: "#FFFFFF",
  surface: "#FFFFFF",
  raised: "#FFFFFF",
  fg: "#211E1B",
  "fg-muted": "#625B55",
  line: "#E3DFDB",
  "line-strong": "#8D8681",
  track: "#E7E3DF",
  primary: brand.claret,
  "primary-hover": claret[900],
  "on-primary": "#FFFFFF",
  "primary-fg": brand.claret,
  "primary-soft": "#F5E8EA",
  lamp: brand.lamplight,
  "on-lamp": brand.ink,
  focus: brand.claret,
  danger: "#C5221A",
  "danger-hover": "#A21711",
  "on-danger": "#FFFFFF",
  "danger-fg": "#B3261E",
  "danger-soft": "#FCEBE9",
  success: "#1C7A45",
  "on-success": "#FFFFFF",
  "success-fg": "#1C7A45",
  "success-soft": "#E4F3E9",
  warning: "#8A5D00",
  "on-warning": "#FFFFFF",
  "warning-fg": "#7A5200",
  "warning-soft": "#FBF1D9",
  info: "#4A6076",
  "on-info": "#FFFFFF",
  "info-fg": "#3F566C",
  "info-soft": "#EBEFF2",
  "chart-1": blue[600],
  "chart-2": lamplight[500],
  "chart-3": claret[700],
  "chart-quiet": "#CDB3B7",
};

export const dark: Theme = {
  canvas: "#151311",
  side: "#1B1816",
  open: "#352E29",
  surface: "#221E1B",
  raised: "#2C2723",
  fg: "#F5F1EC",
  "fg-muted": "#B5ACA4",
  line: "#38322D",
  "line-strong": "#857C74",
  track: "#3A342F",
  // Claret itself is too dark to be seen here. This is the darkest one of its hue that stands out
  // from a card (3:1), and white letters can be read on it.
  primary: "#BE4051",
  "primary-hover": "#C74859",
  "on-primary": "#FFFFFF",
  "primary-fg": "#F0A3AB",
  "primary-soft": "#3A2126",
  lamp: brand.lamplight,
  "on-lamp": brand.ink,
  focus: "#F0A3AB",
  danger: "#C5221A",
  "danger-hover": "#D6382E",
  "on-danger": "#FFFFFF",
  "danger-fg": "#FF9A8C",
  "danger-soft": "#3B1D1A",
  success: "#1C7A45",
  "on-success": "#FFFFFF",
  "success-fg": "#6BCB90",
  "success-soft": "#18301F",
  warning: "#8A5D00",
  "on-warning": "#FFFFFF",
  "warning-fg": "#F1C765",
  "warning-soft": "#362B14",
  info: "#4A6076",
  "on-info": "#FFFFFF",
  "info-fg": "#A9C0D6",
  "info-soft": "#212A32",
  "chart-1": blue[500],
  "chart-2": lamplight[500],
  "chart-3": "#CB5566",
  "chart-quiet": "#6E4A4F",
};

export const fonts = {
  sans: '"DM Sans Variable", "DM Sans", ui-sans-serif, system-ui, sans-serif',
  mono: 'ui-monospace, "SF Mono", "Cascadia Code", "JetBrains Mono", Menlo, Consolas, monospace',
} as const;

/**
 * Sizes, as Tailwind names them: text a little larger than Tailwind's own, and rounder corners.
 * The second value is the height of a line.
 */
export const sizes = {
  "text-xs": ["0.8125rem", "1.4"],
  "text-sm": ["0.9375rem", "1.45"],
  "text-base": ["1rem", "1.5"],
  "text-lg": ["1.0625rem", "1.4"],
  "text-xl": ["1.25rem", "1.35"],
  "text-2xl": ["1.75rem", "1.2"],
  "text-3xl": ["2.125rem", "1.15"],
  "radius-sm": ["0.375rem"],
  "radius-md": ["0.625rem"],
  "radius-lg": ["0.875rem"],
  "radius-xl": ["1.125rem"],
} as const satisfies Record<string, readonly [string, string?]>;

/** Large words stand a little closer together. */
export const tracking = {
  "text-xl": "-0.01em",
  "text-2xl": "-0.02em",
  "text-3xl": "-0.025em",
} as const;
