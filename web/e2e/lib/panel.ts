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

/** Opens a section of the project's page. What is in the others is out of sight, and not found. */
export async function openSection(page: Page, section: Section) {
  const link = page
    .getByRole("navigation", { name: /^Sections of / })
    .getByRole("link", { name: section, exact: true });
  await link.click();
  await expect(link).toHaveAttribute("aria-current", "page");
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
