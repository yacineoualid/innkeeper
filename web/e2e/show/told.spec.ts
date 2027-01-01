// SPDX-License-Identifier: AGPL-3.0-only

import { expect, test } from "@playwright/test";
import { visit } from "../lib/show.ts";

test("whoever goes to another page is taken to its heading", async ({ page }) => {
  await visit(page, "/panel/projects/annas-tulips", "anna");
  await expect(page).toHaveTitle("Good morning, Anna – annas-tulips – Innkeeper");
  const menu = page.getByRole("navigation", { name: "Panel" });
  await menu.getByRole("link", { name: "Email", exact: true }).press("Enter");
  const heading = page.getByRole("heading", { level: 1, name: "Email" });
  await expect(heading).toBeFocused();
  await expect(page).toHaveTitle("Email – annas-tulips – Innkeeper");
  // The next key goes on from there, and not from the menu again.
  await page.keyboard.press("Tab");
  await expect(page.locator("main :focus")).toBeVisible();

  // What one has left is kept out of sight, with its heading. It is not the one that counts.
  await menu.getByRole("link", { name: "Files", exact: true }).click();
  await expect(page).toHaveTitle("Files – annas-tulips – Innkeeper");
  await expect(page.getByRole("heading", { level: 1, name: "Files" })).toBeFocused();
  await menu.getByRole("link", { name: "Email", exact: true }).click();
  await expect(page).toHaveTitle("Email – annas-tulips – Innkeeper");

  // The console says which part of a thing is open.
  await visit(page, "/console/servers/fra-1/ports", "jonas");
  await expect(page).toHaveTitle(/^fra-1: .+ – Innkeeper$/);
});

test("who has gone into a field meanwhile stays there", async ({ page }) => {
  await visit(page, "/console", "jonas");
  await page.getByRole("link", { name: "Customers", exact: true }).click();
  const search = page
    .getByRole("searchbox")
    .or(page.getByLabel(/^Search|^Find/))
    .first();
  await search.fill("tul");
  await page.waitForTimeout(300);
  await expect(search).toBeFocused();
});
