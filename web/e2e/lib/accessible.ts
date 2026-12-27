// SPDX-License-Identifier: AGPL-3.0-only

import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { expect, type Page } from "@playwright/test";
import type { AxeResults, RunOptions } from "axe-core";

const program = readFileSync(createRequire(import.meta.url).resolve("axe-core/axe.min.js"), "utf8");

/**
 * Has axe look at a page as the browser draws it, light and dark, with the contrast that the tests
 * of the components cannot see. What stands in frames of others, such as the fields for a card, is
 * theirs.
 */
export async function expectAccessible(page: Page, name: string) {
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
    // Colours fade from one to the other. Half-way, they have less contrast than either.
    await page.evaluate(() =>
      Promise.allSettled(
        document
          .getAnimations()
          .filter((a) => a instanceof CSSTransition)
          .map((a) => a.finished),
      ),
    );
    // The page's own rules let no other program in. This is not one of the page's.
    await page.evaluate(program);
    const found = await page.evaluate(async () => {
      const { axe } = window as unknown as {
        axe: { run: (what: Document, how: RunOptions) => Promise<AxeResults> };
      };
      const results = await axe.run(document, {
        iframes: false,
        runOnly: {
          type: "tag",
          values: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22a", "wcag22aa"],
        },
      });
      return results.violations.map(
        (v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`,
      );
    });
    expect(found, `${name}, ${colorScheme}`).toEqual([]);
  }
  await page.emulateMedia({ colorScheme: null, reducedMotion: null });
}
