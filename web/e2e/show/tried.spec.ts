// SPDX-License-Identifier: AGPL-3.0-only

import { expect, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { visit } from "../lib/show.ts";

const shop = "/panel/projects/annas-tulips/sites/shop";

test("updates are tried on a copy, and what makes something worse stays out", async ({ page }) => {
  await visit(page, shop, "anna");
  const card = page.getByRole("region", { name: "WordPress of shop" });
  await expect(card).toContainText("They are tried on a copy first");
  await card.getByRole("button", { name: "Update all of shop" }).click();
  await expect(card.getByRole("heading", { name: "The updates are being tried" })).toBeVisible();
  await expect(card.getByText("Copying the files, 364 MiB.")).toBeVisible();
  await expect(card.getByRole("button", { name: "Stop trying updates of shop" })).toBeVisible();
  await expectAccessible(page, "updates that are being tried");

  await expect(card.getByText("One update stayed out")).toBeVisible({ timeout: 40_000 });
  const held = card.getByRole("list", { name: "Updates that stayed out" });
  await expect(held).toContainText("WooCommerce 11.2");
  await expect(held).toContainText("With it, the page Checkout answers with the error 500.");
  await card.getByText("The 4 pages that were looked at").click();
  await expect(card.getByText("210 ms before and 190 ms after")).toBeVisible();
  // It is still there to be had, and nobody makes it by accident.
  await expect(card.getByRole("heading", { name: "An update is there" })).toBeVisible();
  await expect(card.getByRole("checkbox", { name: "WooCommerce (plugin)" })).not.toBeChecked();
  await expectAccessible(page, "what came of trying updates");

  // By itself at night, from now on.
  await card.getByRole("link", { name: "How that goes" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Updates of WordPress");
  const night = page.getByRole("switch", {
    name: "Try updates at night, and make those that make nothing worse",
  });
  await night.click();
  await expect(night).toBeChecked();
  await page.getByLabel("More pages").fill("/offers/\n\n /tulips/ ");
  await page.getByRole("button", { name: "Save the pages" }).click();
  await expect(page.getByRole("button", { name: "Save the pages" })).toBeDisabled();
  await expectAccessible(page, "how updates are cared for");
  await page.getByRole("link", { name: "shop", exact: true }).first().click();
  await expect(page.getByRole("list", { name: "Settings" })).toContainText(
    "Tried at night on a copy, and made if nothing is worse",
  );
});

test("an update can be made without trying, and trying can be stopped", async ({ page }) => {
  await visit(page, shop, "anna");
  const card = page.getByRole("region", { name: "WordPress of shop" });
  await card.getByRole("button", { name: "Update without trying: shop" }).click();
  const sure = page.getByRole("dialog", { name: "Update shop without trying?" });
  await expect(sure).toContainText("The 3 updates are made on the site itself");
  await expectAccessible(page, "an update without trying");
  await sure.getByRole("button", { name: "Cancel" }).click();
  await card.getByRole("button", { name: "Update all of shop" }).click();
  await card.getByRole("button", { name: "Stop trying updates of shop" }).click();
  await expect(card.getByRole("heading", { name: "3 updates are there" })).toBeVisible();
});
