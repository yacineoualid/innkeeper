// SPDX-License-Identifier: AGPL-3.0-only

import { expect, test } from "@playwright/test";
import { type Visitor, visit } from "../lib/show.ts";

/**
 * Takes pictures of the core pages, for putting them beside those of before (compare.ts). It runs
 * only if IK_PICTURES names a folder for them, and never fails for how a page looks.
 */
const folder = process.env.IK_PICTURES;

const pages: [name: string, address: string, as: Visitor][] = [
  ["customer-home", "/panel", "anna"],
  ["customer-project", "/panel/projects/annas-tulips", "anna"],
  ["customer-home-one", "/panel", "miriam"],
  ["customer-home-many", "/panel", "sofia"],
  ["customer-home-none", "/panel", "nora"],
  ["customer-sites", "/panel/projects/annas-tulips/sites", "anna"],
  ["customer-site", "/panel/projects/annas-tulips/sites/shop", "anna"],
  ["customer-site-down", "/panel/projects/cafe-lumen/sites/website", "luca"],
  ["customer-lately", "/panel/projects/annas-tulips/lately", "anna"],
  ["customer-email", "/panel/projects/annas-tulips/email", "anna"],
  ["customer-mailbox", "/panel/projects/annas-tulips/email/hello@annas-tulips.example", "anna"],
  ["customer-domains", "/panel/projects/annas-tulips/domains", "anna"],
  ["customer-domain", "/panel/projects/annas-tulips/domains/annas-tulips.example", "anna"],
  ["customer-files", "/panel/projects/annas-tulips/files", "anna"],
  ["customer-ways", "/panel/projects/annas-tulips/files/ways", "anna"],
  ["customer-backups", "/panel/projects/annas-tulips/backups", "anna"],
  ["customer-bills", "/panel/bills", "anna"],
  ["customer-help", "/panel/help", "anna"],
  ["host-overview", "/console", "jonas"],
  ["host-customers", "/console/customers", "jonas"],
  ["host-customer", "/console/customers/annas-tulips", "jonas"],
  ["host-tickets", "/console/support", "jonas"],
  ["host-ticket", "/console/support/t1", "jonas"],
  ["host-orders", "/console/sales/orders", "jonas"],
  ["host-shop", "/console/sales/shop", "jonas"],
  ["host-products", "/console/sales", "jonas"],
  ["host-product", "/console/sales/products/product-medium", "jonas"],
  ["host-not-paid", "/console/sales/not-paid", "jonas"],
  ["host-servers", "/console/servers", "jonas"],
  ["host-server", "/console/servers/fra-1", "jonas"],
  ["host-settings", "/console/settings", "jonas"],
  ["stranger-shop", "/store", "mara"],
  ["stranger-order", "/store/order/medium", "mara"],
  ["stranger-ordered", "/store/done/making", "mara"],
  ["stranger-bill", "/pay/k7Qm", "mara"],
  ["stranger-sign-in", "/sign-in", "mara"],
  ["stranger-invited", "/invite#token=project", "mara"],
  ["stranger-cancel", "/cancel", "mara"],
];

const kinds = {
  light: { colorScheme: "light", viewport: { width: 1440, height: 900 } },
  dark: { colorScheme: "dark", viewport: { width: 1440, height: 900 } },
  phone: { colorScheme: "light", viewport: { width: 390, height: 844 } },
  "phone-dark": { colorScheme: "dark", viewport: { width: 390, height: 844 } },
} as const;

test.skip(!folder, "IK_PICTURES names no folder");

for (const [kind, { colorScheme, viewport }] of Object.entries(kinds)) {
  test.describe(kind, () => {
    test.use({ colorScheme, viewport, contextOptions: { reducedMotion: "reduce" } });
    for (const [name, address, as] of pages) {
      test(name, async ({ page }) => {
        await visit(page, address, as);
        await page.evaluate(() => document.fonts.ready);
        const path = `${folder}/${name}.${kind}.png`;
        await page.screenshot({ path, fullPage: true, animations: "disabled", caret: "hide" });
        expect(path).toContain(name);
      });
    }
  });
}
