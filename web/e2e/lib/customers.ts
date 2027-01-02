// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Page } from "@playwright/test";
import { confirmed } from "./newcomer.ts";

/** What of a customer has a page of its own, behind theirs. */
export type CustomerPart =
  | "projects"
  | "products"
  | "bills"
  | "address"
  | "terms"
  | "people"
  | "programs"
  | "places"
  | "brand"
  | "reseller";

/** Opens the list from wherever the page is, by its address. */
async function list(page: Page) {
  await page.goto("/console/customers");
  await expect(page.getByRole("heading", { name: "Customers", level: 1 })).toBeVisible();
}

/**
 * Adds a customer in the console's window for it, and goes to their page. It returns the link of the
 * invitation: without an email relay, and only then, it is shown.
 */
export async function addCustomer(page: Page, who: { name: string; email: string }) {
  await list(page);
  await page.getByRole("button", { name: "New customer" }).click();
  const fresh = page.getByRole("dialog", { name: "New customer" });
  await fresh.getByLabel("Name", { exact: true }).fill(who.name);
  await fresh.getByLabel("Owner's email address").fill(who.email);
  const here = page.getByRole("dialog", { name: `${who.name} is here` });
  await confirmed(page, () => fresh.getByRole("button", { name: "Add customer" }).click(), here);
  const link = here.getByLabel("Invitation link");
  const invitation = (await link.isVisible()) ? await link.inputValue() : "";
  await expect(here).toContainText(
    invitation ? `Send this link to ${who.email}` : /An email with a link goes to/,
  );
  await here.getByRole("link", { name: "Their page" }).click();
  await expect(page.getByRole("heading", { name: who.name, level: 1 })).toBeVisible();
  return invitation;
}

/** Opens a customer's page from the list, or one part of what belongs to them. */
export async function openCustomer(page: Page, name: string, part?: CustomerPart) {
  await list(page);
  await page
    .getByRole("table", { name: "Customers" })
    .getByRole("link", { name, exact: true })
    .click();
  await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible();
  if (part) await openPart(page, part);
}

/** Opens a part of a customer's from their page, or from another part. */
export async function openPart(page: Page, part: CustomerPart) {
  const [, , , id] = new URL(page.url()).pathname.split("/");
  await page.goto(`/console/customers/${id}/${part}`);
}

/** Removes the customer whose page is open. They have no projects any more. */
export async function removeCustomer(page: Page, name: string) {
  await page.getByRole("button", { name: /^Remove this customer/ }).click();
  await page.getByRole("button", { name: "Remove customer", exact: true }).click();
  await confirmed(
    page,
    () => page.getByRole("button", { name: `Remove ${name}`, exact: true }).click(),
    page.getByRole("heading", { name: "Customers", level: 1 }),
  );
}
