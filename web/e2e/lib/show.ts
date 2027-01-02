// SPDX-License-Identifier: AGPL-3.0-only

import type { Page } from "@playwright/test";

/**
 * Who goes through the show house: Anna has a shop and a journal, and Jonas runs the host. Of the other customers,
 * Miriam has one site, Sofia nine, Nora none yet, that of Luca does not
 * work, and into that of Tom somebody has broken. Olga has just installed Innkeeper. Mara has no account
 * anywhere: she sees what strangers see.
 */
export type Visitor =
  | "anna"
  | "jonas"
  | "luca"
  | "mara"
  | "miriam"
  | "nora"
  | "olga"
  | "sofia"
  | "tom";

/** It is always the same morning there, so that a page looks the same each time. */
const morning = new Date("2026-12-30T09:11:00+01:00");

/** The addresses of the panel and the console, one for each page. */
export const addresses: Record<Visitor, string[]> = {
  anna: [
    "/panel",
    ...[
      "",
      "/sites",
      "/new-site",
      "/new-site/files",
      "/new-site/ghost",
      "/domains",
      "/domains/annas-tulips.example",
      "/domains/annas-tulpen.example",
      "/email",
      "/email/hello@annas-tulips.example",
      "/email/info@annas-tulips.example",
      "/email/annas-tulips.example",
      "/email/from-a-list",
      "/email/new-address",
      "/apps",
      "/databases",
      "/files",
      "/files/ways",
      "/backups",
      "/backups/b1",
      "/backups/b1/files",
      "/backups/b1/mail",
      "/security",
      "/bring",
      "/use",
      "/lately",
      ...[
        "",
        "/address",
        "/runs",
        "/visitors",
        "/redirects",
        "/filter",
        "/answers",
        "/apps",
        "/care",
        "/updates",
        "/speed",
        "/requests",
        "/logs",
      ].map((part) => `/sites/shop${part}`),
    ].map((s) => `/panel/projects/annas-tulips${s}`),
    "/panel/products",
    "/panel/domains",
    "/panel/wordpress",
    // An email leads there, and it leads on to the page of the domain.
    "/panel/domains/annas-tulips/o-annas-tulips.example",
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
  luca: ["/panel", "/panel/projects/cafe-lumen/sites/website"],
  // Her plan has room for one site, and that is there.
  miriam: ["/panel", "/panel/projects/praxis-dr-vogt/new-site"],
  nora: ["/panel"],
  sofia: [
    "/panel",
    "/panel/projects/studio-kern/sites/chor-am-kanal",
    "/panel/projects/studio-kern/apps",
    "/panel/projects/studio-kern/apps/umami/containers",
    "/panel/projects/studio-kern/databases",
  ],
  tom: [
    "/panel/projects/harbour-books/security",
    "/panel/bills",
    "/panel/bills/harbour-books/i1190",
  ],
  jonas: [
    "/panel/projects/annas-tulips",
    "/panel/projects/annas-tulips/sites/shop",
    "/console",
    "/console/needs",
    "/console/ask",
    "/console/servers",
    "/console/servers/fra-1",
    "/console/servers/fra-1/work",
    "/console/servers/fra-1/ports",
    "/console/servers/fra-2/disk",
    "/console/advice",
    "/console/guard",
    "/console/updates",
    "/console/accounts",
    "/console/domains",
    "/console/wordpress",
    "/console/moves",
    "/console/moves/from/old",
    "/console/moves/marinaweb",
    "/console/moves/gasthof",
    "/console/moves/spielplatz",
    "/console/customers",
    "/console/customers/annas-tulips",
    "/console/customers/cafe-lumen",
    "/console/customers/annas-tulips/projects",
    "/console/customers/annas-tulips/products",
    "/console/customers/annas-tulips/bills",
    "/console/customers/annas-tulips/address",
    "/console/customers/annas-tulips/terms",
    "/console/customers/annas-tulips/people",
    "/console/customers/annas-tulips/programs",
    "/console/customers/annas-tulips/places",
    "/console/customers/annas-tulips/brand",
    "/console/customers/annas-tulips/reseller",
    "/console/reports",
    "/console/resellers",
    "/console/plans",
    ...[
      "",
      "/products/new",
      "/products/product-medium",
      "/products/product-room",
      "/products/product-care",
      "/orders",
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
    "/console/bills/harbour-books/i1190",
    "/console/bills/weingut-hall/i1210",
    "/console/bills/paper-moon/i41",
    "/console/support",
    "/console/support/t1",
    "/console/support/t4",
    "/console/support/settings",
    "/console/support/aside",
    "/console/support/numbers",
    "/console/answers",
    "/console/answers/news",
    "/console/answers/status",
    "/console/brands",
    "/console/staff",
    "/console/programs",
    "/console/programs/webhooks",
    "/console/audit",
    "/console/jobs",
    "/console/account",
    "/console/settings",
    "/console/setup",
  ],
  olga: ["/console/setup"],
  mara: [
    "/store",
    "/store/order/medium",
    "/store/order/large#domain=annas-tulips.example",
    "/store/done/making",
    "/store/done/there",
    "/store/done/transfer",
    "/store/domains#name=my-bakery",
    "/store/text/terms",
    "/store/help",
    "/store/news",
    "/pay/k7Qm",
    "/pay/paid",
    "/sign-in",
    "/recover",
    "/recover#token=lost",
    "/invite#token=project",
    "/invite#token=staff",
    "/invite#token=ordered",
    "/confirm#token=hers",
    "/enter",
    "/cancel",
    "/withdraw",
    "/report",
    "/setup",
  ],
};

/** Opens an address as somebody, and waits until all its answers are there. */
export async function visit(page: Page, address: string, as: Visitor) {
  await page.clock.setFixedTime(morning);
  const [path, part] = address.split("#");
  await page.goto(`${path}?as=${as}${part ? `#${part}` : ""}`);
  await page.locator("main h1").first().waitFor();
  await page.waitForLoadState("networkidle");
}
