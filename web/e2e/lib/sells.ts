// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Locator, type Page } from "@playwright/test";

// What the host sells, and what was ordered, in one place for all tests (ADR-0084).

/** Opens the page on which one makes a product, and gives its form. */
export async function newProductForm(page: Page): Promise<Locator> {
  await page.goto("/console/sales");
  await page.getByRole("link", { name: "New product" }).click();
  return page.getByRole("form", { name: "New product" });
}

/** Another price on the form of a product: what it costs, and how often. */
export async function addPrice(form: Locator, paid: string, amount: string, currency = "EUR") {
  const before = await form.getByRole("group", { name: /^Price \d+$/ }).count();
  await form.getByRole("button", { name: "Add a price" }).click();
  const price = form.getByRole("group", { name: `Price ${before + 1}` });
  await price.getByLabel("Currency").selectOption(currency);
  await price.getByLabel("Paid").selectOption({ label: paid });
  await price.getByLabel("Amount").fill(amount);
}

/** Adds the product of the form, which leads to its page. */
export async function addProduct(form: Locator, name: string) {
  const page = form.page();
  await form.getByRole("button", { name: "Add product" }).click();
  await expect(page.getByRole("heading", { level: 1, name, exact: true })).toBeVisible();
}

/** Opens the page of a product by its name, from the list of all. */
export async function openProduct(page: Page, name: string) {
  await page.goto("/console/sales");
  await page
    .getByRole("table", { name: "Products" })
    .getByRole("link", { name, exact: true })
    .click();
  await expect(page.getByRole("heading", { level: 1, name, exact: true })).toBeVisible();
}

/** What was ordered: a row for each order. */
export const orderRows = (page: Page): Locator =>
  page.getByRole("table", { name: "Orders" }).getByRole("rowgroup").last().getByRole("row");

/** Lets the host's account at a registrar be used here. What shows that it is, comes back. */
export async function connectRegistrar(page: Page, name: string, password: string) {
  await page.goto("/console/sales/domains");
  await page.getByRole("button", { name: "Connect Openprovider…" }).click();
  const connect = page.getByRole("form", { name: "Connect Openprovider" });
  await connect.getByLabel("Name").fill(name);
  await connect.getByLabel("Password").fill(password);
  await page.getByRole("dialog").getByRole("button", { name: "Connect", exact: true }).click();
}
