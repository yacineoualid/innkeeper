// SPDX-License-Identifier: AGPL-3.0-only

import { expect, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { visit } from "../lib/show.ts";

test("the accounts of an old server, those that need somebody, and many at once", async ({
  page,
}) => {
  await visit(page, "/console/moves", "jonas");
  await page.getByRole("link", { name: "server1.oldhost.example" }).click();
  await expect(page.getByText("212 accounts of cPanel. 67 are live here.")).toBeVisible();
  const which = page.getByRole("group", { name: "Where they are" });
  await which.getByText("Need you 3").click();
  const table = page.getByRole("table", { name: "Accounts" });
  await expect(table.getByRole("row")).toHaveCount(4);
  await expectAccessible(page, "the accounts that need somebody");
  await which.getByText("Ready to switch over").click();
  await page.getByLabel("Find an account").fill("web00");
  await page.getByLabel(/^Choose all 9 of these/).check();
  await expect(page.getByRole("button", { name: "Compare 9" })).toBeVisible();
  await page.getByRole("button", { name: "Switch 9 over…" }).click();
  await expectAccessible(page, "the window before many are switched over");
  await page.getByRole("button", { name: "Not yet" }).click();
  await page.getByRole("button", { name: "Bring all 29…" }).click();
  await expectAccessible(page, "the window before many come");
  await page.getByRole("button", { name: "Not now" }).click();
});

test("how they come, in windows", async ({ page }) => {
  await visit(page, "/console/moves/from/old", "jonas");
  await page.getByRole("button", { name: "Change… How many at once" }).click();
  await page.getByLabel("Accounts at once").selectOption("5");
  await expectAccessible(page, "how many come at once");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Five at once, as fast as it goes")).toBeVisible();
  await page.getByRole("button", { name: "Show them…" }).click();
  await expectAccessible(page, "which plans the packages become");
  await page.getByRole("button", { name: "Done" }).click();
  await page.getByRole("button", { name: "Pause" }).click();
  await expect(page.getByText("Nothing new begins")).toBeVisible();
  await page.getByRole("button", { name: "More", exact: true }).click();
  await page.getByRole("menuitem", { name: "How it went, without names…" }).click();
  await page.getByRole("button", { name: "Write the report" }).click();
  await expect(page.getByRole("region", { name: "The report" })).toContainText("Accounts: 212");
  await expectAccessible(page, "a report without names");
});

test("one account that is good enough", async ({ page }) => {
  await visit(page, "/console/moves/marinaweb", "jonas");
  const lamp = page.getByRole("region", { name: "Needs you" });
  await expect(lamp).toContainText("Two of 6 pages are worse here");
  await lamp.getByRole("button", { name: "It is good enough" }).click();
  await expect(lamp).toHaveCount(0);
  await expect(page.getByText(/^Worse here, accepted/)).toBeVisible();
  await page.getByText(/^All 6 lines$/).click();
  await expectAccessible(page, "one account with all lines");
});
