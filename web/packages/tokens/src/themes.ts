// SPDX-License-Identifier: Apache-2.0

import { palette } from "./palette.ts";

const { claret, lamplight, neutral, red, green, amber, blue } = palette;

/**
 * Semantic colour roles. Components use these, never raw scale values, so
 * light and dark themes (and, later, host branding) only change this map.
 */
export interface Theme {
  /** Page background. */
  canvas: string;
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
  /** Primary buttons and active navigation. */
  primary: string;
  "primary-hover": string;
  "on-primary": string;
  /** Links and primary-coloured text. */
  "primary-fg": string;
  /** Highlights and badges: always with on-accent text. */
  accent: string;
  "on-accent": string;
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
}

export type Role = keyof Theme;

export const light: Theme = {
  canvas: neutral[50],
  surface: "#FFFFFF",
  raised: "#FFFFFF",
  fg: neutral[900],
  "fg-muted": neutral[700],
  line: neutral[200],
  "line-strong": neutral[500],
  primary: claret[800],
  "primary-hover": claret[900],
  "on-primary": "#FFFFFF",
  "primary-fg": claret[800],
  accent: lamplight[300],
  "on-accent": neutral[900],
  focus: claret[600],
  danger: red[600],
  "danger-hover": red[700],
  "on-danger": "#FFFFFF",
  "danger-fg": red[700],
  "danger-soft": red[50],
  success: green[700],
  "on-success": "#FFFFFF",
  "success-fg": green[700],
  "success-soft": green[50],
  warning: amber[600],
  "on-warning": "#FFFFFF",
  "warning-fg": amber[700],
  "warning-soft": amber[50],
  info: blue[600],
  "on-info": "#FFFFFF",
  "info-fg": blue[700],
  "info-soft": blue[50],
  "chart-1": blue[600],
  "chart-2": lamplight[500],
  "chart-3": claret[700],
};

export const dark: Theme = {
  canvas: neutral[900],
  surface: "#36322E",
  raised: "#3E3936",
  fg: neutral[50],
  "fg-muted": neutral[300],
  line: neutral[800],
  "line-strong": neutral[500],
  // A lighter claret with ink text: a claret-800 or claret-600 fill is below
  // 3:1 against the ink canvas, too faint to show an active or selected state.
  primary: claret[400],
  "primary-hover": claret[300],
  "on-primary": neutral[900],
  "primary-fg": claret[300],
  accent: lamplight[300],
  "on-accent": neutral[900],
  focus: lamplight[300],
  danger: red[600],
  "danger-hover": red[700],
  "on-danger": "#FFFFFF",
  "danger-fg": red[300],
  "danger-soft": red[950],
  success: green[700],
  "on-success": "#FFFFFF",
  "success-fg": green[300],
  "success-soft": green[950],
  warning: amber[600],
  "on-warning": "#FFFFFF",
  "warning-fg": amber[300],
  "warning-soft": amber[950],
  info: blue[600],
  "on-info": "#FFFFFF",
  "info-fg": blue[300],
  "info-soft": blue[950],
  "chart-1": blue[500],
  "chart-2": lamplight[500],
  "chart-3": "#CB5566",
};

export const fonts = {
  sans: '"DM Sans Variable", "DM Sans", ui-sans-serif, system-ui, sans-serif',
  mono: 'ui-monospace, "SF Mono", "Cascadia Code", "JetBrains Mono", Menlo, Consolas, monospace',
} as const;
