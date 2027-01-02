// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Page } from "@playwright/test";

interface Walk {
  /** What Tab can go to, in words. */
  all: string[];
  reached: string[];
  /** What looks the same with the focus as without it. */
  unseen: string[];
}

/**
 * Goes through a page with the Tab key alone. Everything that one can use has to be reached, and to show that
 * one is there.
 */
export async function expectByKeyboard(page: Page, where: string) {
  const most = await page.evaluate(() => {
    const usable =
      'a[href], button:not(:disabled), input:not(:disabled, [type="hidden"]), select:not(:disabled), textarea:not(:disabled), summary, [tabindex="0"]';
    const name = (e: Element) => {
      const by = (e.getAttribute("aria-labelledby") ?? "").split(" ").filter(Boolean);
      const said =
        e.getAttribute("aria-label") ||
        by.map((id) => document.getElementById(id)?.textContent).join(" ") ||
        (e as HTMLInputElement).labels?.[0]?.textContent ||
        e.textContent ||
        e.querySelector("img")?.alt;
      return `${e.tagName.toLowerCase()} ${(said ?? "").replace(/\s+/g, " ").trim()}`.slice(0, 80);
    };
    /** How it and what is around it look, as the sign for the focus can be at any of them. */
    const look = (e: Element) => {
      const looks: string[] = [];
      let at: Element | null = e;
      for (let i = 0; i < 5 && at; i++, at = at.parentElement) {
        for (const part of [null, "::before", "::after"]) {
          const s = getComputedStyle(at, part);
          const line = s.outlineStyle === "none" ? "" : s.outlineStyle + s.outlineWidth;
          looks.push(line, s.boxShadow, s.borderColor, s.backgroundColor);
        }
      }
      return looks.join("|");
    };
    const closed = (e: Element) => {
      // What unfolds its own list is there, unless that is in a list which is folded itself.
      const own = e.tagName === "SUMMARY" ? e.parentElement?.parentElement : e;
      return !!own?.closest("details:not([open])");
    };
    (document.activeElement as HTMLElement | null)?.blur();
    const before = new Map<Element, string>();
    for (const e of document.querySelectorAll<HTMLElement>(usable)) {
      const r = e.getBoundingClientRect();
      if (e.tabIndex < 0 || !r.width || !r.height) continue;
      if (getComputedStyle(e).visibility === "hidden" || closed(e)) continue;
      if (e.closest('[inert], [aria-hidden="true"]')) continue;
      // Of several to choose from, Tab goes to the one that is chosen, or else to the first.
      if (e instanceof HTMLInputElement && e.type === "radio" && !e.checked) continue;
      before.set(e, look(e));
    }
    const walk: Walk = { all: [...before.keys()].map(name), reached: [], unseen: [] };
    const seen = new Set<Element>();
    addEventListener("focusin", (event) => {
      const e = event.target as Element;
      if (seen.has(e) || !before.has(e)) return;
      seen.add(e);
      walk.reached.push(name(e));
      // A button for a file is the browser's own.
      if (look(e) === before.get(e) && (e as HTMLInputElement).type !== "file") {
        walk.unseen.push(name(e));
      }
    });
    (window as unknown as { ikWalk: Walk }).ikWalk = walk;
    return before.size;
  });
  // A few more than there are: frames, and what is there for the keyboard alone.
  for (let i = 0; i < most + 8; i++) await page.keyboard.press("Tab");
  const walk = await page.evaluate(() => (window as unknown as { ikWalk: Walk }).ikWalk);
  expect([...walk.reached].sort(), `${where}: what Tab goes to`).toEqual([...walk.all].sort());
  expect(walk.unseen, `${where}: one does not see that one is there`).toEqual([]);
  const nameless = walk.all.filter((n) => /^\S+\s*$/.test(n));
  expect(nameless, `${where}: what has no name`).toEqual([]);
}

/** A page has a title of its own, one heading of the first level, and no gaps in the levels below. */
export async function expectToldApart(page: Page, where: string) {
  await expect(page.locator("main h1:visible"), where).toHaveCount(1);
  await expect(page, `${where}: a title of its own`).not.toHaveTitle(
    /^(|Innkeeper|Nordlicht Hosting)$/,
  );
  const levels = await page
    .locator("h1:visible, h2:visible, h3:visible, h4:visible, h5:visible")
    .evaluateAll((all) => all.map((h) => [Number(h.tagName[1]), h.textContent] as const));
  const gaps = levels.filter(([l], i) => l > (levels[i - 1]?.[0] ?? 0) + 1);
  expect(gaps, `${where}: headings with none above them`).toEqual([]);
}

/**
 * Words that stand apart on a page are apart for whoever hears them, too. What counts is what the browser hands
 * on: it drops a lone space between two things in a row.
 */
export async function expectWordsApart(page: Page, where: string) {
  const stuck = await page.evaluate(() => {
    const inline = "span, strong, em, time, code, b, i, small, abbr";
    /** What the text belongs to, past all that only gives it a look. */
    const around = (n: Node) => {
      const looks: Element[] = [];
      let e = n.parentElement;
      for (; e?.matches(inline) && !e.hasAttribute("role"); e = e.parentElement) looks.push(e);
      return { of: e, looks };
    };
    const space = (e: Element, where: "::before" | "::after") =>
      /^"\s/.test(getComputedStyle(e, where).content);
    /** Whether the text has a space there that is not dropped, as one at the end of a line or of a box is. */
    const hasSpace = (n: Node, at: number) => {
      if (!/\s/.test(n.nodeValue?.[at] ?? "")) return false;
      const range = document.createRange();
      range.setStart(n, at);
      range.setEnd(n, at + 1);
      return (range.getClientRects()[0]?.width ?? 0) > 0;
    };
    const found: string[] = [];
    let last:
      | {
          text: string;
          spaced: boolean;
          of: Element | null;
          in: Element;
          looks: Element[];
          box: DOMRect;
        }
      | undefined;
    const texts = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    for (let n = texts.nextNode(); n; n = texts.nextNode()) {
      const parent = n.parentElement;
      if (!parent || parent.closest("[aria-hidden=true], [hidden], script, style")) continue;
      const range = document.createRange();
      range.selectNodeContents(n);
      const box = range.getClientRects()[0];
      if (!box) continue; // it is not there for anybody
      const text = n.nodeValue ?? "";
      const { of, looks } = around(n);
      if (last && last.of === of && last.in !== parent && !/^\s*[.,:;!?)]/.test(text)) {
        const apart =
          box.left - last.box.right > 2.5 ||
          box.left < last.box.left ||
          Math.abs(box.top - last.box.top) > 8;
        const spaced =
          last.spaced ||
          /[:;,.]\s*$/.test(last.text) ||
          hasSpace(n, 0) ||
          last.looks.some((e) => !e.contains(n) && space(e, "::after")) ||
          looks.some((e) => !last?.looks.includes(e) && space(e, "::before"));
        if ((apart || /\s$/.test(last.text) || /^\s/.test(text)) && !spaced)
          found.push(`${last.text.slice(-30)}|${text.slice(0, 30)}`);
      }
      last = { text, spaced: hasSpace(n, text.length - 1), of, in: parent, looks, box };
    }
    return found;
  });
  expect(stuck, `${where}: words that are read as one`).toEqual([]);
}

/** One button is filled on a page: what most people do there. What stands in a window has its own. */
export async function expectOneMainButton(page: Page, where: string) {
  const filled = await page
    .locator("main :is(a, button).bg-primary:visible")
    .evaluateAll((all) =>
      all.filter((b) => !b.closest('[role="dialog"]')).map((b) => b.textContent?.trim()),
    );
  expect(filled.length, `${where}: ${filled.join(", ")}`).toBeLessThanOrEqual(1);
}
