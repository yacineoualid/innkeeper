// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Locator, type Page } from "@playwright/test";

// What the host does with bills, in one place for all tests (ADR-0084).

/** The list of all bills: a row for each. */
export const billRows = (page: Page): Locator =>
  page
    .getByRole("table", { name: "Bills" })
    .getByRole("row")
    .filter({ has: page.getByRole("link") });

/** Opens a bill by its number, from the list of all. */
export async function findBill(page: Page, number: string) {
  await page.goto("/console/sales/bills");
  await page.getByLabel("Find a bill").fill(number);
  await billRows(page).getByRole("link", { name: number, exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: `Bill ${number}` })).toBeVisible();
}

/** Issues the draft that is open, and returns its number. */
export async function issueIt(page: Page): Promise<string> {
  await page.getByRole("button", { name: "Issue it…" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Issue it", exact: true }).click();
  const heading = page.getByRole("heading", { level: 1, name: /^Bill INV-/ });
  await expect(heading).toBeVisible();
  return /INV-[\d-]*\d/.exec((await heading.textContent()) ?? "")?.[0] ?? "none";
}

/** How the bill that is open stands, in the words beside its number. */
export const billIs = (page: Page, word: string): Locator =>
  page.getByRole("main").locator("header").getByText(word, { exact: true });

/** Writes down that what is owed for the bill that is open came, all of it. */
export async function paid(page: Page) {
  await page.getByRole("button", { name: "Write a payment down…" }).click();
  await page.getByRole("button", { name: "Write it down" }).click();
  await expect(billIs(page, "Paid")).toBeVisible();
}

/** Takes back the bill that is open, all of it. */
export async function takeBack(page: Page, why: string) {
  await page.getByRole("button", { name: /^Take it back…/ }).click();
  const window = page.getByRole("dialog", { name: "Take it back" });
  await window.getByLabel("Why").fill(why);
  await window.getByRole("button", { name: "Write the credit note" }).click();
  await expect(window).toHaveCount(0);
}

/** Has bills come by themselves from now on. */
export async function turnBillsOn(page: Page) {
  await page.goto("/console/sales/renewals");
  await page.getByRole("button", { name: "Turn automatic bills on…" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Turn them on" }).click();
  await expect(page.getByText(/^Bills come by themselves\./)).toBeVisible();
}

/** Has letters go out about bills that are late. */
export async function turnLettersOn(page: Page) {
  await page.goto("/console/sales/not-paid");
  await page.getByRole("button", { name: "Turn letters on…" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Turn them on" }).click();
  await expect(page.getByText(/Letters go out by themselves\./)).toBeVisible();
}

/** The bill with this number in the list of those that are late. */
export const lateBill = (page: Page, number: string): Locator =>
  page
    .getByRole("list", { name: "Not paid", exact: true })
    .locator(":scope > li")
    .filter({ has: page.getByRole("link", { name: number, exact: true }) });

/** Whose sales the page is about, if several firms sell here. */
export const whoseSales = (page: Page): Locator => page.getByRole("button", { name: /^Sales of/ });

/** Looks at the sales of another firm. */
export async function chooseFirm(page: Page, name: string) {
  await whoseSales(page).click();
  await page.getByRole("menuitemradio", { name, exact: true }).click();
  await expect(whoseSales(page)).toHaveText(`Sales of ${name}`);
}
