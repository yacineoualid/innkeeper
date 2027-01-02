// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Locator, type Page } from "@playwright/test";

/** The parts of a server's page. */
type Part = "How it does" | "What it does" | "Who gets in";

/** A server in the list: by its name, or the first one. */
export const serverLinks = (page: Page) =>
  page
    .getByRole("table", { name: "Servers" })
    .or(page.getByRole("list", { name: "Servers", exact: true }))
    .getByRole("link");

/** Opens a server's page at one of its parts. */
export async function openServer(page: Page, part: Part, which = serverLinks(page).first()) {
  await page.goto("/console/servers");
  await which.click();
  const tabs = page.getByRole("navigation", { name: /^Sections of / });
  await tabs.getByRole("link", { name: part }).click();
  await expect(tabs.getByRole("link", { name: part })).toHaveAttribute("aria-current", "page");
}

/** What was set up once, by what it is about, such as "Disk limits". */
export const rule = (page: Page, name: string): Locator =>
  page
    .getByRole("listitem")
    .filter({ has: page.getByRole("heading", { name, exact: true, level: 3 }) });
