// SPDX-License-Identifier: Apache-2.0

import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { contrastRatio } from "./contrast.ts";
import { themeCSS, tokensCSS } from "./css.ts";
import { brand, palette } from "./palette.ts";
import { dark, light, type Role, type Theme } from "./themes.ts";

const AA_TEXT = 4.5;
const AA_UI = 3;

describe("contrastRatio", () => {
  it("matches the WCAG reference values", () => {
    expect(contrastRatio("#000000", "#FFFFFF")).toBeCloseTo(21, 5);
    expect(contrastRatio("#FFFFFF", "#FFFFFF")).toBeCloseTo(1, 5);
    expect(contrastRatio("#777777", "#FFFFFF")).toBeCloseTo(4.48, 2);
  });
});

describe("palette", () => {
  it("contains the brand colours unchanged", () => {
    expect(palette.claret[800]).toBe(brand.claret);
    expect(palette.lamplight[300]).toBe(brand.lamplight);
    expect(palette.neutral[900]).toBe(brand.ink);
    expect(palette.neutral[50]).toBe(brand.linen);
  });

  it("gets darker at every step", () => {
    for (const [name, scale] of Object.entries(palette)) {
      const values = Object.values(scale);
      for (let i = 1; i < values.length; i++) {
        expect(
          contrastRatio(values[i] as string, "#FFFFFF"),
          `${name} step ${i} must be darker than step ${i - 1}`,
        ).toBeGreaterThan(contrastRatio(values[i - 1] as string, "#FFFFFF"));
      }
    }
  });
});

// [foreground, backgrounds, minimum ratio]
const pairs: [Role, Role[], number][] = [
  ["fg", ["canvas", "side", "open", "surface", "raised", "track", "primary-soft"], AA_TEXT],
  ["fg-muted", ["canvas", "side", "open", "surface", "raised", "primary-soft"], AA_TEXT],
  ["primary-fg", ["canvas", "side", "open", "surface", "raised", "primary-soft"], AA_TEXT],
  ["on-primary", ["primary", "primary-hover"], AA_TEXT],
  ["on-lamp", ["lamp"], AA_TEXT],
  ["on-danger", ["danger", "danger-hover"], AA_TEXT],
  ["on-success", ["success"], AA_TEXT],
  ["on-warning", ["warning"], AA_TEXT],
  ["on-info", ["info"], AA_TEXT],
  ["danger-fg", ["canvas", "surface", "raised", "danger-soft"], AA_TEXT],
  ["success-fg", ["canvas", "surface", "raised", "success-soft"], AA_TEXT],
  ["warning-fg", ["canvas", "surface", "raised", "warning-soft"], AA_TEXT],
  ["info-fg", ["canvas", "surface", "raised", "info-soft"], AA_TEXT],
  ["focus", ["canvas", "side", "surface", "raised"], AA_UI],
  ["line-strong", ["canvas", "side", "surface", "raised"], AA_UI],
  ["primary", ["canvas", "side", "surface"], AA_UI],
  ["fg", ["track"], AA_UI],
  ["chart-1", ["surface"], AA_UI],
  ["chart-2", ["surface"], AA_UI],
  ["chart-3", ["surface"], AA_UI],
];

describe.each([
  ["light", light],
  ["dark", dark],
] as [string, Theme][])("%s theme", (_, theme) => {
  it.each(pairs)("%s meets its contrast minimum", (fg, backgrounds, min) => {
    for (const bg of backgrounds) {
      expect(contrastRatio(theme[fg], theme[bg]), `${fg} on ${bg}`).toBeGreaterThanOrEqual(min);
    }
  });

  it("keeps danger visibly different from the primary colour", () => {
    expect(theme.danger).not.toBe(theme.primary);
    expect(theme["danger-fg"]).not.toBe(theme["primary-fg"]);
  });

  it("has the lamp for nothing else", () => {
    const same = (Object.keys(theme) as Role[]).filter((r) => theme[r] === theme.lamp);
    expect(same).toEqual(["lamp"]);
  });
});

describe("generated CSS", () => {
  it.each([
    ["tokens.css", tokensCSS],
    ["theme.css", themeCSS],
  ])("%s is up to date (run `pnpm tokens`)", (file, render) => {
    const committed = readFileSync(new URL(`../${file}`, import.meta.url), "utf8");
    expect(committed).toBe(render());
  });
});
