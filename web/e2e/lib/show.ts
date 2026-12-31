// SPDX-License-Identifier: AGPL-3.0-only

import type { Page } from "@playwright/test";

/** Who goes through the show house: Anna has a shop, and Jonas runs the host. */
export type Visitor = "anna" | "jonas";

/** It is always the same morning there, so that a page looks the same each time. */
const morning = new Date("2026-12-30T09:11:00+01:00");

/** The addresses of the panel and the console, one for each page. */
export const addresses: Record<Visitor, string[]> = {
  anna: [
    "/panel",
    ...[
      "",
      "/sites",
      "/domains",
      "/email",
      "/apps",
      "/databases",
      "/files",
      "/backups",
      "/security",
      "/bring",
    ].map((s) => `/panel/projects/annas-tulips${s}`),
    "/panel/products",
    "/panel/domains",
    "/panel/bills",
    "/panel/people",
    "/panel/programs",
    "/panel/help",
    "/panel/help/t4",
    "/panel/account",
    "/panel/news",
    "/panel/needs",
    "/panel/dns",
  ],
  jonas: [
    "/console",
    "/console/needs",
    "/console/ask",
    "/console/servers",
    "/console/servers/fra-1",
    "/console/servers/fra-2/disk",
    "/console/advice",
    "/console/guard",
    "/console/updates",
    "/console/accounts",
    "/console/domains",
    "/console/moves",
    "/console/customers",
    "/console/customers/annas-tulips",
    "/console/reports",
    "/console/resellers",
    "/console/plans",
    ...[
      "",
      "/shop",
      "/vouchers",
      "/domains",
      "/renewals",
      "/bills",
      "/payments",
      "/not-paid",
      "/ways-to-pay",
      "/numbers",
      "/taxes",
      "/books",
      "/terms",
      "/seller",
      "/whmcs",
    ].map((s) => `/console/sales${s}`),
    "/console/support",
    "/console/support/t1",
    "/console/support/numbers",
    "/console/answers",
    "/console/answers/news",
    "/console/answers/status",
    "/console/brands",
    "/console/staff",
    "/console/programs",
    "/console/audit",
    "/console/jobs",
    "/console/account",
    "/console/settings",
    "/console/setup",
  ],
};

/** Opens an address as somebody, and waits until all its answers are there. */
export async function visit(page: Page, address: string, as: Visitor) {
  await page.clock.setFixedTime(morning);
  await page.goto(`${address}?as=${as}`);
  await page.locator("main h1").first().waitFor();
  await page.waitForLoadState("networkidle");
}
