// SPDX-License-Identifier: AGPL-3.0-only

import type { Page } from "@playwright/test";

/** What it takes to do something. */
export interface Effort {
  /** How often one presses, with the mouse or a finger. Choosing from a list is one. */
  clicks: number;
  /** How many fields one writes in. */
  fields: number;
  /** How many other pages one goes to on the way. */
  pages: number;
}

/** Counts what somebody does on a page, also if it leads to another one or away. */
export async function countOn(page: Page): Promise<Effort> {
  const effort: Effort = { clicks: 0, fields: 0, pages: 0 };
  await page.exposeFunction("ikCount", (what: "clicks" | "fields") => {
    effort[what]++;
  });
  await page.addInitScript(() => {
    const count = (what: string) =>
      (window as unknown as { ikCount: (what: string) => void }).ikCount(what);
    const written = new WeakSet<EventTarget>();
    addEventListener("pointerdown", (e) => e.isTrusted && count("clicks"), true);
    addEventListener(
      "input",
      (e) => {
        const at = e.target;
        if (at instanceof HTMLSelectElement) return count("clicks");
        const writes =
          at instanceof HTMLTextAreaElement ||
          (at instanceof HTMLInputElement && !["checkbox", "radio", "file"].includes(at.type));
        if (writes && !written.has(at)) {
          written.add(at);
          count("fields");
        }
      },
      true,
    );
  });
  let path = "";
  page.on("framenavigated", (frame) => {
    if (frame !== page.mainFrame()) return;
    const next = new URL(frame.url()).pathname;
    if (path && next !== path) effort.pages++;
    path = next;
  });
  return effort;
}
