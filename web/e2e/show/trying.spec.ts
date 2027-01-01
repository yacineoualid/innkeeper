// SPDX-License-Identifier: AGPL-3.0-only

import { expect, test } from "@playwright/test";
import { visit } from "../lib/show.ts";

// What two people who run servers are asked to do here (docs/trying-the-interface.md). It has to be possible.

test("a site that is broken is put back from its ticket, and works again", async ({ page }) => {
  await visit(page, "/console/support/t1", "jonas");
  await page.getByRole("button", { name: "Put last night’s version back…" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("checkbox")).toHaveCount(1);
  await expect(dialog.getByRole("checkbox", { name: "website" })).toBeChecked();
  await dialog.getByRole("button", { name: "Go back" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText(/^I put cafe-lumen\.example back to how it was /)).toBeVisible();
  const back = page.getByRole("region", { name: "What was put back" });
  await expect(back).toContainText("It is being put back");
  await expect(back).toContainText("It is put back", { timeout: 15_000 });
  await page.getByRole("link", { name: "Overview", exact: true }).click();
  await expect(page.getByText("3 customers wait for an answer")).toBeVisible();
  await expect(page.getByText("cafe-lumen.example does not work")).toHaveCount(0);
});

test("somebody gets more time to pay, and one reads until when", async ({ page }) => {
  await visit(page, "/console/sales/not-paid", "jonas");
  const bill = page.getByRole("listitem").filter({ has: page.getByText("N-2026-1190") });
  await expect(bill.getByText("Stands still")).toBeVisible();
  await bill.getByRole("button", { name: /^Give more time/ }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("They can pay until").fill("2027-01-08");
  await dialog.getByLabel("Why").fill("They pay next week");
  await dialog.getByRole("button", { name: "Give more time" }).click();
  await expect(dialog).toBeHidden();
  await expect(bill.getByText(/^More time until .+: “They pay next week\.”$/)).toBeVisible();
});

test("a domain leads to whose it is", async ({ page }) => {
  await visit(page, "/console", "jonas");
  await page.keyboard.press("Control+k");
  const find = page.getByRole("dialog");
  await find.getByRole("combobox").fill("olive-and-salt.example");
  await expect(find.getByRole("option").first()).toContainText("Olive and Salt");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/projects\/olive-and-salt\//);
});
