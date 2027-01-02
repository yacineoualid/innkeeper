// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Page, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { visit } from "../lib/show.ts";

/** A copy of a WordPress site, and the way of what was changed in it to the live site (ADR-0087). */
const sites = "/panel/projects/annas-tulips/sites";
const at = (page: Page) => decodeURIComponent(new URL(page.url()).pathname).slice(sites.length);

async function makeCopy(page: Page) {
  await visit(page, `${sites}/shop`, "anna");
  await page.getByRole("button", { name: "Make a copy" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Make a copy" }).click();
  await expect.poll(() => at(page)).toBe("/shop-copy");
}

test("a copy is made, and says what it does not do", async ({ page }) => {
  await makeCopy(page);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("A copy of shop is being made");
  await expect(page.getByText("Copying the files, 364 MiB.")).toBeVisible();
  await expectAccessible(page, "a copy being made");
  const copy = page
    .locator("section")
    .filter({ has: page.getByRole("heading", { name: /^A copy of shop, made today/ }) });
  await expect(copy).toContainText("It sends no mail. Read the 2 that it kept");
  await expect(copy).toContainText("Stripe is in test mode.");
  await expect(copy).toContainText("It does not offer Blumenpay");
  await expectAccessible(page, "a copy");

  await copy.getByRole("link", { name: "Read the 2 that it kept" }).click();
  const order = page.getByRole("button", { name: /Your order #1042 has been received/ });
  await order.click();
  const mail = page.getByRole("dialog", { name: "Your order #1042 has been received" });
  await expect(mail).toContainText("thank you for your order");
  await expectAccessible(page, "a mail that was kept");
  await page.keyboard.press("Escape");
  await expect(order).toBeFocused();

  // It is in the list, and the live site knows it.
  await page.getByRole("navigation").getByRole("link", { name: "Sites", exact: true }).click();
  await expect(page.getByRole("list", { name: "Sites" })).toContainText(
    "A copy of shop, to try things on",
  );
});

test("what was changed in a copy goes to the live site, and nothing else", async ({ page }) => {
  await makeCopy(page);
  await page.getByRole("link", { name: "Bring changes to shop" }).click();
  await expect(
    page.getByText("Since the copy was made, shop has got 3 orders and 12 comments."),
  ).toBeVisible();
  // What was worked on is chosen, but for what somebody has changed on the live site, too.
  await expect(page.getByRole("checkbox", { name: "WooCommerce (plugin)" })).toBeChecked();
  await expect(page.getByRole("checkbox", { name: "Spring sale (page)" })).toBeChecked();
  const both = page.getByRole("checkbox", { name: "Opening hours (page)" });
  await expect(both).not.toBeChecked();
  await expect(
    page.getByRole("checkbox", { name: "Other settings, of WordPress and of plugins" }),
  ).not.toBeChecked();
  await expectAccessible(page, "what was changed in a copy");
  await both.check();
  await page.getByRole("button", { name: "Bring 7 things to shop" }).click();
  const ask = page.getByRole("dialog");
  await expect(ask).toContainText("What was changed on shop is lost: Opening hours (page).");
  await expectAccessible(page, "the question before it");
  await ask.getByRole("button", { name: "Bring them" }).click();

  await expect.poll(() => at(page)).toBe("/shop");
  const card = page.getByRole("region", { name: "WordPress of shop" });
  await expect(card).toContainText("Bringing the changes from the copy");
  await expect(card).toContainText("What was changed in the copy is here now, and the site works.");
  await expect(card.getByRole("button", { name: /Undo the last change/ })).toBeVisible();

  // Only what was left is still there to bring.
  await page.getByRole("link", { name: "shop-copy" }).click();
  await page.getByRole("link", { name: "Bring changes to shop" }).click();
  await expect(page.getByRole("checkbox")).toHaveCount(1);
});

test("a copy goes with all that was made for it", async ({ page }) => {
  await makeCopy(page);
  await page.getByRole("button", { name: "Remove the copy…" }).click();
  await expect(page.getByRole("dialog")).toContainText("shop stays as it is");
  await page.getByRole("button", { name: "Remove shop-copy" }).click();
  await expect.poll(() => at(page)).toBe("");
  await expect(page.getByRole("list", { name: "Sites" })).not.toContainText("A copy of shop");
});
