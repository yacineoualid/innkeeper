// SPDX-License-Identifier: AGPL-3.0-only

import { expect, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { visit } from "../lib/show.ts";

/** Taxes, numbers, and what the host says once (ADR-0084). */

test("the taxes in sentences, and a sale to try", async ({ page }) => {
  await visit(page, "/console/sales/taxes", "jonas");
  const rules = page.getByRole("list", { name: "How your sales are taxed" });
  await expect(rules.getByText("You charge 19% VAT in Germany")).toBeVisible();
  const who = page.getByRole("group", { name: "Who buys" });
  await expect(page.getByText("A private person in France buys Medium.")).toBeVisible();
  await expect(page.getByText("€10.00 are yours, and €2.00 the tax office's.")).toBeVisible();
  await who.getByText("A firm in France").click();
  await expect(page.getByText(/the firm pays it in France itself/)).toBeVisible();
  await who.getByText("Somebody else…").click();
  const form = page.getByRole("form", { name: "Try a sale" });
  await form.getByLabel("Buyer's country").selectOption({ label: "Spain" });
  await form.getByRole("button", { name: "Try it" }).click();
  await expect(form.getByText("21% VAT of Spain, where they are.")).toBeVisible();
  await expectAccessible(page, "a sale to somebody else");

  await page.getByRole("button", { name: "Change… Other countries" }).click();
  await page.getByLabel("One more country").selectOption({ label: "Norway" });
  await expectAccessible(page, "the window with other countries");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(rules.getByText("You are registered in Switzerland and Norway")).toBeVisible();
  // The rest is as it was.
  await expect(rules.getByText("You are in the One-Stop-Shop")).toBeVisible();
  for (const [button, window] of [
    ["Change… At home", "How you stand with the tax office"],
    ["Change… In the rest of the EU", "Consumers in the EU"],
    ["Change… Buyers in the USA", "Buyers in the USA"],
    ["Add one… Rates of your own", "A rate of your own"],
  ] as const) {
    await page.getByRole("button", { name: button }).click();
    await expect(page.getByRole("dialog", { name: window })).toBeVisible();
    await expectAccessible(page, `the window “${window}”`);
    await page.keyboard.press("Escape");
  }
});

test("the numbers, and the months behind them", async ({ page }) => {
  await visit(page, "/console/sales/numbers", "jonas");
  await expect(page.getByText(/^It grows\. Twelve came in /)).toBeVisible();
  await expect(
    page.getByRole("list", { name: "What brings it" }).getByRole("listitem"),
  ).toHaveCount(5);
  await page.getByRole("button", { name: "All months" }).click();
  const months = page.getByRole("table", { name: "What changed, by month" });
  await expect(months.getByRole("row")).toHaveCount(13);
  await expect(months).toBeInViewport();
  await page.getByRole("button", { name: "By month" }).click();
  await expect(page.getByRole("dialog", { name: "What is to come, by month" })).toBeVisible();
  await expectAccessible(page, "the window with what is to come");
});

test("the ways to pay, and the texts", async ({ page }) => {
  await visit(page, "/console/sales/ways-to-pay", "jonas");
  await expect(page.getByText(/^To DE02 1203/)).toBeVisible();
  await page.getByRole("button", { name: "Replace the key…" }).click();
  await expectAccessible(page, "the window with another key");
  await page.getByRole("button", { name: "Cancel" }).click();
  await page.goto("/console/sales/terms");
  await page.getByRole("button", { name: "Retire Terms of service" }).click();
  await expectAccessible(page, "the window that retires a text");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Add a text" }).click();
  await expect(page.getByRole("form", { name: "New text" })).toBeVisible();
  await expectAccessible(page, "a new text");
});
