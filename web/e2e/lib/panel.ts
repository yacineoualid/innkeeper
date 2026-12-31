// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Locator, type Page } from "@playwright/test";

/** The sections of a project's page. */
export type Section =
  | "Overview"
  | "Sites"
  | "Domains"
  | "Email"
  | "Apps"
  | "Databases"
  | "Security"
  | "Files and access"
  | "Backups";

/** Opens the first page of whoever has one project: that project, without a list to choose from. */
export async function goToOnlyProject(page: Page) {
  await page.goto("/panel");
  await expect(page).toHaveURL(/\/panel\/projects\/[\w-]+$/);
}

/** Opens a project from the first page of the panel. Whoever has only that one is led to it. */
export async function goToProject(page: Page, name: string) {
  const there = page.getByRole("heading", { name, level: 1, exact: true });
  const link = page
    .getByRole("list", { name: /^Projects/ })
    .getByRole("link", { name, exact: true });
  await page.goto("/panel");
  await expect(there.or(link)).toBeVisible();
  if (await link.isVisible()) await link.click();
  await expect(there).toBeVisible();
}

/** What customers call a section, in their menu, and its tab if it is one of two. */
const inMenu: Partial<Record<Section, string[]>> = {
  Overview: ["Home"],
  Apps: ["Apps and databases", "Apps"],
  Databases: ["Apps and databases", "Databases"],
};

/**
 * Opens a section of the project: the staff have them above its page, and customers in the menu. What is in
 * the others is out of sight, and not found.
 */
export async function openSection(page: Page, section: Section) {
  const own = page.getByRole("navigation", { name: "Customer panel" });
  const above = page.getByRole("navigation", { name: /^Sections of / });
  const staff = page.getByRole("navigation", { name: "Admin console" });
  await expect(own.or(staff)).toBeVisible();
  const [first = section, tab] = (await own.isVisible()) ? (inMenu[section] ?? [section]) : [];
  const steps = (await own.isVisible())
    ? [own.getByRole("link", { name: first, exact: true })]
    : [above.getByRole("link", { name: section, exact: true })];
  if (tab) steps.push(above.getByRole("link", { name: tab, exact: true }));
  for (const link of steps) {
    await link.click();
    await expect(link).toHaveAttribute("aria-current", "page");
  }
}

/** A card of a page, by its title. */
export function card(page: Page, title: string): Locator {
  return page
    .locator("section")
    .filter({ has: page.getByRole("heading", { name: title, exact: true, level: 2 }) });
}

/** An entry of a list, by a text in it. */
export function entry(page: Page, list: string, name: string): Locator {
  return page
    .getByRole("list", { name: list, exact: true })
    .locator(":scope > li")
    .filter({ has: page.getByText(name, { exact: true }) });
}

/** Pastes text where the cursor is, as an editor takes it. */
export async function paste(page: Page, text: string) {
  await page.evaluate((t) => {
    const clipboardData = new DataTransfer();
    clipboardData.setData("text/plain", t);
    document.activeElement?.dispatchEvent(
      new ClipboardEvent("paste", { clipboardData, bubbles: true, cancelable: true }),
    );
  }, text);
}
