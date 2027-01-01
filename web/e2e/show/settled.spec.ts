// SPDX-License-Identifier: AGPL-3.0-only

import { expect, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { changeSetting, chooseMore, saveSetting, setting } from "../lib/set.ts";
import { visit } from "../lib/show.ts";

test("a setting is found by another word for it, and changed in a window", async ({ page }) => {
  await visit(page, "/console/settings", "jonas");
  await page.getByLabel("Find a setting").fill("watchdog");
  await expect(page.getByRole("heading", { level: 3 })).toHaveText(["If this server is off"]);
  await expectAccessible(page, "one setting that was found");
  await changeSetting(page, "If this server is off");
  await expectAccessible(page, "the window of a setting");
  await page.getByLabel("Watchdog", { exact: true }).fill("https://hc.example/ping/1");
  await saveSetting(page);
  await expect(setting(page, "If this server is off")).toContainText("hc.example tells you");
  await page.getByLabel("Find a setting").fill("stripe");
  await page.getByRole("link", { name: "Ways to pay" }).click();
  await expect(page).toHaveURL(/\/console\/sales\/ways-to-pay$/);
});

test("the windows of the settings", async ({ page }) => {
  await visit(page, "/console/settings", "jonas");
  await page.getByRole("button", { name: "Show how to change it…" }).click();
  await expectAccessible(page, "how the panel gets another address");
  await page.getByRole("button", { name: "Done" }).click();
  for (const name of [
    "Name servers",
    "This server's addresses",
    "Addresses of hel-1",
    "What this server sends",
    "The mail of your projects",
    "Where they go",
    "How long they stay",
    "Whose model is asked",
    "The model, and what it may cost",
    "What it does for your customers",
  ]) {
    await changeSetting(page, name);
    await expectAccessible(page, `the window of ${name}`);
    await page.getByRole("button", { name: "Cancel" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
  }
  await page.getByRole("button", { name: "Would it arrive?" }).click();
  await page.getByRole("button", { name: "Run the checks" }).click();
  await expect(page.getByText("Port 25 to other mail servers is open.")).toBeVisible();
  await expectAccessible(page, "whether mail would arrive");
});

test("name servers elsewhere, and a domain for new sites", async ({ page }) => {
  await visit(page, "/console/settings", "jonas");
  await page.getByRole("button", { name: "Add one…" }).click();
  await page.getByLabel("Its name").fill("ns.backup.example");
  await page.getByLabel("Its addresses").fill("198.51.100.99");
  await page.getByRole("button", { name: "Add it and make a key" }).click();
  await expect(page.getByLabel("Secret", { exact: true })).toBeVisible();
  await expectAccessible(page, "what the name server elsewhere is told");
  await page.getByRole("button", { name: "Done" }).click();
  await expect(page.getByRole("list", { name: "Copies" })).toContainText("ns.backup.example");
  const form = await changeSetting(page, "New sites");
  await form.getByLabel("Domain").fill("sites.nordlicht.example");
  await saveSetting(page);
  await expect(page.getByRole("list", { name: "Records to enter" })).toContainText(
    "*.sites.nordlicht.example A",
  );
  await expectAccessible(page, "a domain that does not lead here");
});

test("somebody is let in, and may do something else", async ({ page }) => {
  await visit(page, "/console/staff", "jonas");
  await page.getByRole("button", { name: "Let somebody in…" }).click();
  await expectAccessible(page, "the window that lets somebody work here");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Change… Mira Schulz" }).click();
  await page.getByText("They do not work here any more").click();
  await expectAccessible(page, "somebody of the staff");
});

test("a brand in its windows", async ({ page }) => {
  await visit(page, "/console/brands", "jonas");
  for (const what of ["Name and address", "Colour and logo", "Emails", "Name servers"]) {
    await page.getByRole("button", { name: `Change… ${what} of Ostwind Webspace` }).click();
    await expectAccessible(page, `${what} of a brand`);
    await page.keyboard.press("Escape");
  }
  await page.getByRole("switch", { name: "The shop of Ostwind Webspace" }).click();
  await expect(page.getByText("It is open while yours is")).toBeVisible();
  await page.getByRole("button", { name: "Remove… Ostwind Webspace" }).click();
  await expectAccessible(page, "the question before a brand goes");
});

test("a program with its key, and one that goes", async ({ page }) => {
  await visit(page, "/console/programs", "jonas");
  await page.getByRole("button", { name: "Make a program…" }).click();
  const form = page.getByRole("form", { name: "Make a program" });
  await form.getByLabel("Name", { exact: true }).fill("Door");
  await expectAccessible(page, "the window for a program");
  await form.getByRole("button", { name: "Make it, with a key" }).click();
  await expect(page.getByLabel("Key", { exact: true })).toHaveValue("ikp_not-a-real-key_n3w1");
  await expectAccessible(page, "the key of a program");
  await page.getByRole("button", { name: "I have it" }).click();
  await chooseMore(page, "Door", "Remove…");
  await expectAccessible(page, "the question before a program goes");
  await page.getByRole("button", { name: "Remove Door" }).click();
  await expect(page.getByText("Door", { exact: true })).toHaveCount(0);
  await page.getByRole("link", { name: "Webhooks" }).click();
  await page.getByRole("button", { name: "Try it: Bookkeeping" }).click();
  await expect(page.getByText(/^It arrived\. The answer was 204/)).toBeVisible();
  await chooseMore(page, "Bookkeeping", "What was sent");
  await expectAccessible(page, "what was sent to a webhook");
});

test("a link leads to one of the groups", async ({ page }) => {
  await visit(page, "/console/settings#ai", "jonas");
  await expect(page.getByRole("heading", { name: "AI", exact: true })).toBeInViewport();
});
