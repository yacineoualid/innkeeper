// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Locator, type Page } from "@playwright/test";

/** One of the sentences of the settings, by its name. */
export const setting = (page: Page, name: string): Locator =>
  page
    .getByRole("listitem")
    .filter({ has: page.getByRole("heading", { name, exact: true, level: 3 }) });

/** Opens the settings, and the window in which one of them is changed. It returns the form in it. */
export async function openSetting(page: Page, name: string): Promise<Locator> {
  await page.goto("/console/settings");
  return changeSetting(page, name);
}

/** The same on the page that is open. What the button says depends on whether there was something before. */
export async function changeSetting(page: Page, name: string): Promise<Locator> {
  await page.getByRole("button", { name: new RegExp(`^[^…]+… ${name}$`) }).click();
  const form = page.getByRole("form", { name, exact: true });
  await expect(form).toBeVisible();
  return form;
}

/** Saves what stands in the window, and waits until it is gone: the server may try something first. */
export async function saveSetting(page: Page, timeout = 30_000) {
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0, { timeout });
}

/** Chooses something from the menu of a thing in a list. */
export async function chooseMore(page: Page, name: string, what: string) {
  await page.getByRole("button", { name: `More for ${name}`, exact: true }).click();
  await page.getByRole("menuitem", { name: what, exact: true }).click();
}
