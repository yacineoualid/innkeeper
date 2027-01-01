// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Page, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { type Visitor, visit } from "../lib/show.ts";

/** "Find or do" (ADR-0080), in a browser. */
const field = (page: Page) =>
  page.getByRole("combobox", { name: "What do you want to find or do?" });
const options = (page: Page) => page.getByRole("option");
const chosen = (page: Page) => page.getByRole("option", { selected: true });

async function type(page: Page, words: string) {
  await page.keyboard.press("Control+k");
  await expect(field(page)).toBeFocused();
  await page.keyboard.type(words);
}

test("a customer adds a mailbox with a few letters and Enter", async ({ page }) => {
  await visit(page, "/panel", "anna");
  await type(page, "mail");
  await expect(options(page).filter({ hasText: "orders@annas-tulips.example" })).toBeVisible();
  await expect(chosen(page)).toContainText("Add a mailbox");
  await expectAccessible(page, "the finder");
  await field(page).fill("mailbox lea");
  await expect(chosen(page)).toContainText("Add the mailbox lea@annas-tulips.example");
  await page.keyboard.press("Enter");
  // It opens over the page on which one is, and what was typed is in no address.
  const window = page.getByRole("dialog", { name: "Add a mailbox" });
  await expect(window.getByLabel("Its address")).toHaveValue("lea");
  await expect(window.getByLabel("Its address")).toBeFocused();
  expect(new URL(page.url()).pathname).toBe("/panel/projects/annas-tulips");
  expect(page.url()).not.toContain("lea");
  await page.keyboard.press("Enter");
  await expect(
    page.getByRole("dialog", { name: /^lea@annas-tulips\.example is there$/ }),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toBeHidden();
});

test("the host goes into a customer, and to where one looks as they do", async ({ page }) => {
  await visit(page, "/console", "jonas");
  await type(page, "lumen");
  await expect(chosen(page)).toContainText("Café Lumen");
  await page.keyboard.press("ArrowRight");
  await expect(options(page).filter({ hasText: "3 mailboxes" })).toBeVisible();
  await expect(chosen(page)).toContainText("Look as Café Lumen sees it");
  await expectAccessible(page, "within a customer");
  await page.keyboard.press("Enter");
  const why = page.getByLabel("Why do you look? The customer can read this.");
  await expect(why).toBeFocused();
  await expect(page.getByRole("dialog", { name: /as Café Lumen sees it$/ })).toBeInViewport();
});

test("on a phone it has the whole screen, and takes what is typed at once", async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 780 });
  await visit(page, "/panel", "anna");
  await page.getByRole("button", { name: "Find or do" }).click();
  // Without a wait: the list of what there is may still be on its way.
  await page.keyboard.type("orders");
  await expect(field(page)).toHaveValue("orders");
  await expect(chosen(page)).toContainText("orders@annas-tulips.example");
  await expectAccessible(page, "the finder on a phone");
  const wider = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(wider, "pixels that stand out").toBeLessThanOrEqual(0);
  await page.getByRole("button", { name: "Close" }).click();
  await page.getByRole("button", { name: "Find or do" }).click();
  await expect(field(page)).toHaveValue("");
});

test("what was opened lately is there again, until somebody signs out", async ({ page }) => {
  await visit(page, "/panel", "anna");
  await type(page, "orders");
  await expect(chosen(page)).toContainText("orders@");
  await page.keyboard.press("Enter");
  const mailbox = page.getByRole("dialog", { name: "orders@annas-tulips.example" });
  await expect(mailbox.locator(":focus")).toBeVisible();
  await page.keyboard.press("Control+k");
  const lately = page.getByRole("group", { name: "You opened lately" });
  await expect(lately.getByRole("option")).toHaveText(/^orders@annas-tulips\.example/);
  await page.keyboard.press("Escape");
  await expect(field(page)).toBeHidden();
  await page.keyboard.press("Escape");
  await expect(mailbox).toBeHidden();
  await page.getByRole("button", { name: /^Account:/ }).click();
  await page.getByRole("menuitem", { name: "Sign out" }).click();
  await expect.poll(() => page.evaluate(() => localStorage.getItem("innkeeper.opened"))).toBeNull();
});

/**
 * All that one can do, from a page on which nothing of it is: it leads to a page that has what was meant, in view
 * and with the focus in it.
 */
const doings: Record<string, [Visitor, string]> = {
  "a customer": ["anna", "/panel"],
  "the host": ["jonas", "/console"],
};
for (const [who, [as, at]] of Object.entries(doings)) {
  test(`all that ${who} can do leads somewhere`, async ({ page }) => {
    test.setTimeout(120_000);
    await visit(page, at, as);
    // Each has a name of its own. "a" is in nearly all of them, and only the first ones are shown.
    const names = new Set<string>();
    for (const words of [
      ..."add let take set look bring make forward open upload download install".split(" "),
      ..."give order cancel ask write answer never say update".split(" "),
    ]) {
      await type(page, words);
      await expect(page.getByRole("dialog").getByRole("status")).toHaveText(/result/);
      for (const o of await page.getByRole("group", { name: "Do" }).getByRole("option").all()) {
        names.add(((await o.locator("span.font-medium").textContent()) ?? "").trim());
      }
      await page.keyboard.press("Escape");
      await expect(field(page)).toBeHidden();
    }
    console.log(`${who}: ${[...names].join(", ")}`);
    expect(names.size).toBeGreaterThan(14);
    for (const name of names) {
      if (/WordPress$|^Open \w+$/.test(name)) continue; // a new tab
      await visit(page, at, as);
      await type(page, name);
      await expect(chosen(page), name).toContainText(name);
      await page.keyboard.press("Enter");
      await expect(field(page)).toBeHidden();
      // Whatever a page had to bring into view, it has done so: nothing is asked of it any more.
      await expect
        .poll(() => page.evaluate(() => history.state?.asked ?? "nothing"), { message: name })
        .toBe("nothing");
      await expect(page.locator("#page"), name).not.toContainText("There is no such");
    }
  });
}
