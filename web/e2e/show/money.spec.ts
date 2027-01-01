// SPDX-License-Identifier: AGPL-3.0-only

import { expect, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { billIs, billRows, findBill, lateBill } from "../lib/bills.ts";
import { visit } from "../lib/show.ts";

/** What the host does with bills and payments (ADR-0084). */

test("the bills of all, the late ones, and one by its number", async ({ page }) => {
  await visit(page, "/console/sales/bills", "jonas");
  await expect(page.getByText("€210.00 is owed, and €186.00 of it is late.")).toBeVisible();
  await expect(billRows(page)).toHaveCount(20);
  const which = page.getByRole("group", { name: "Which bills" });
  await which.getByText(/^Late/).click();
  await expect(billRows(page)).toHaveCount(3);
  await expect(billRows(page).first()).toContainText("days late");
  await which.getByText(/^All/).click();
  await page.getByLabel("Find a bill").fill("hall");
  await expect(billRows(page)).toHaveCount(1);
  await expect(billRows(page)).toContainText("Not sent yet");

  await page.getByRole("button", { name: "Write a bill" }).click();
  const whose = page.getByRole("dialog", { name: "Who is the bill for?" });
  await expectAccessible(page, "the window that asks whose bill it is");
  await whose.getByLabel("Customer", { exact: true }).fill("yoga");
  await whose.getByRole("link", { name: "Northside Yoga" }).click();
  await expect(page.getByRole("form", { name: "New bill" })).toBeVisible();
});

test("one bill: what comes of it, a payment, and what can be taken back", async ({ page }) => {
  await visit(page, "/console/sales/bills", "jonas");
  const year = await page.evaluate(() => new Date().getFullYear());
  await findBill(page, `N-${year}-1190`);
  await expect(billIs(page, "6 days late")).toBeVisible();
  const steps = page.getByRole("list", { name: "What happens with it" }).getByRole("listitem");
  await expect(steps.filter({ hasText: "The project harbour-books stands still" })).toBeVisible();
  await expect(steps.last()).toContainText("The contract ends");
  await page.getByRole("button", { name: "Write a payment down…" }).click();
  const payment = page.getByRole("dialog", { name: "Write a payment down" });
  await expect(payment.getByLabel("Amount in EUR")).toHaveValue("12.00");
  await expectAccessible(page, "the window in which a payment is written down");
  await payment.getByRole("button", { name: "Cancel" }).click();
  await page.getByRole("button", { name: /^Take it back…/ }).click();
  await expect(page.getByRole("dialog", { name: "Take it back" })).toBeVisible();
  await expectAccessible(page, "the window that takes a bill back");
});

test("gives more time for a late bill, and says how letters go out", async ({ page }) => {
  await visit(page, "/console/sales/not-paid", "jonas");
  const year = await page.evaluate(() => new Date().getFullYear());
  const late = lateBill(page, `N-${year}-1190`);
  await expect(late.getByRole("listitem")).toHaveCount(5);
  await late.getByRole("button", { name: /^Give more time…/ }).click();
  await expectAccessible(page, "the window that gives more time");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "How letters go out" }).click();
  const letters = page.getByRole("dialog", { name: "How letters go out" });
  await expect(letters.getByLabel("Days until the first one")).toHaveValue("3");
  await expectAccessible(page, "the window about letters");
});

test("books what came, once somebody has looked at what is not clear", async ({ page }) => {
  await visit(page, "/console/sales/payments", "jonas");
  await expect(page.getByText("Eight payments wait. Five are clear.")).toBeVisible();
  const odd = page.getByRole("list", { name: "Look at these" });
  await odd.getByRole("button", { name: /^Yes, that one: .* M\. Ashby$/ }).click();
  await expect(odd.locator(":scope > li")).toHaveCount(2);
  await odd.getByRole("button", { name: /^No customer’s… .* Finanzamt Frankfurt$/ }).click();
  await expectAccessible(page, "the window that takes a payment off the list");
  await page.getByRole("button", { name: "Take it off the list" }).click();
  await expect(odd.locator(":scope > li")).toHaveCount(1);
  await page.getByRole("button", { name: "Book 6 payments" }).click();
  await expect(page.getByText("6 payments are booked.")).toBeVisible();
  await expect(page.getByRole("list", { name: "These are clear" })).toHaveCount(0);
});

test("changes how renewals work, one rule at a time", async ({ page }) => {
  await visit(page, "/console/sales/renewals", "jonas");
  await expect(page.getByText(/^Bills come by themselves\. Eight are due/)).toBeVisible();
  for (const what of [
    "Bills that come by themselves",
    "Reminders of what renews",
    "Projects whose product has ended",
  ]) {
    await page.getByRole("button", { name: `Change… ${what}` }).click();
    await expectAccessible(page, what);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
  }
});
