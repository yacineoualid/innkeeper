// SPDX-License-Identifier: AGPL-3.0-only

import { expect, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { visit } from "../lib/show.ts";

/** Known holes in WordPress sites (ADR-0089): on the page of a site, and in the list of all. */
const shop = "/panel/projects/annas-tulips/sites/shop";

test("a hole that anybody can use is closed with one click, tried on a copy first", async ({
  page,
}) => {
  await visit(page, shop, "anna");
  const card = page.getByRole("region", { name: "WordPress of shop" });
  const hole = card
    .getByRole("alert")
    .or(card.getByRole("status"))
    .filter({ hasText: "Contact Form 7 6.4 has a hole that anybody can use" });
  await expect(hole).toContainText(
    "Anybody can get at its files. There is one more. Version 6.5 closes all of them.",
  );
  await hole.getByText("All 2 of Contact Form 7").click();
  await expect(hole.getByRole("link", { name: "CVE-2026-48101" })).toHaveAttribute(
    "href",
    "https://www.cve.org/CVERecord?id=CVE-2026-48101",
  );
  await card.getByText("Known holes in 2 others").click();
  const others = card.getByRole("list", { name: "Known holes of shop" });
  await expect(others).toContainText("WooCommerce 11.1");
  await expect(others).toContainText("No update closes it yet.");
  await expectAccessible(page, "known holes of a site");

  // What no update closes can be turned off.
  await others.getByRole("button", { name: "Turn it off: Slide Show on shop" }).click();
  const sure = page.getByRole("dialog", { name: "Turn Slide Show off?" });
  await expectAccessible(page, "turning a plugin off");
  await sure.getByRole("button", { name: "Turn it off" }).click();

  await hole.getByRole("button", { name: "Close them: Contact Form 7 on shop" }).click();
  await expect(card.getByRole("heading", { name: "The updates are being tried" })).toBeVisible();
  await expect(card.getByText("shop is up to date, and works")).toBeVisible({ timeout: 40_000 });
  await expect(hole).toHaveCount(0);

  // From now on by itself, if somebody wants that.
  await page.goto(`${shop}/updates`);
  const closes = page.getByRole("switch", {
    name: "Close holes that anybody can use, within the hour",
  });
  await closes.click();
  await expect(closes).toBeChecked();
  await expectAccessible(page, "how known holes are cared for");
});

test("all WordPress sites are in one list, and updated with one click", async ({ page }) => {
  await visit(page, "/console/wordpress", "jonas");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("WordPress");
  const list = page.getByRole("list", { name: "WordPress sites" });
  await expect(list.getByRole("listitem").first()).toContainText("A hole that anybody can use");
  await expectAccessible(page, "all WordPress sites");

  // Who has it, and in which version?
  await page.getByLabel("Search").fill("woo");
  await expect(list.getByRole("listitem")).toHaveCount(1);
  await expect(list).toContainText("WooCommerce 11.1, and 11.2 is there");
  await page.getByLabel("Search").fill("nobody has this");
  await expect(page.getByText("No site is like that")).toBeVisible();
  await page.getByLabel("Search").fill("");

  await page.getByRole("checkbox", { name: "Choose all that are shown" }).check();
  await page.getByRole("button", { name: /^Update( \d+ sites| what is chosen)$/ }).click();
  await expect(list).toContainText("Waits for its turn");

  const all = page.getByRole("switch", {
    name: "Close holes that anybody can use on all sites, within the hour",
  });
  await all.click();
  await expect(all).toBeChecked();
  await expect(page.getByText("By the public list of holes (CVE)")).toBeVisible();
});
