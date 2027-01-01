// SPDX-License-Identifier: AGPL-3.0-only

import { expect, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { addresses, type Visitor, visit } from "../lib/show.ts";
import {
  expectByKeyboard,
  expectOneMainButton,
  expectToldApart,
  expectWordsApart,
} from "../lib/walk.ts";

/** What every page has to be, whatever is on it. */
for (const as of Object.keys(addresses) as Visitor[]) {
  for (const address of addresses[as]) {
    test(`${address}, as ${as}`, async ({ page }) => {
      const broke: string[] = [];
      page.on("pageerror", (e) => broke.push(String(e)));
      await visit(page, address, as);
      expect(broke, "what broke on the page").toEqual([]);
      const unknown = await page.evaluate(() => [
        ...(window as unknown as { showUnknown: Set<string> }).showUnknown,
      ]);
      expect(unknown, "made up, and unknown to the API").toEqual([]);

      await expectAccessible(page, address);
      await expectToldApart(page, address);
      await expectWordsApart(page, address);
      // In the shop, each plan has a button.
      if (as !== "mara") await expectOneMainButton(page, address);
      await expectByKeyboard(page, address);

      // A phone of 360 pixels: nothing may stand out to the side.
      await page.setViewportSize({ width: 360, height: 780 });
      // It is behind what is open at the side. The setup, and what strangers see, have the page to themselves.
      if (address !== "/console/setup" && as !== "mara") {
        await page.getByRole("navigation", { name: /, in short$/, includeHidden: true }).waitFor();
      }
      const wider = await page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
      );
      expect(wider, "pixels that stand out on a phone").toBeLessThanOrEqual(0);
    });
  }
}
