// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Page, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { visit } from "../lib/show.ts";

// The small windows in which somebody adds a mailbox, a domain and a database (ADR-0081).

const project = "/panel/projects/annas-tulips";
const dialog = (page: Page) => page.getByRole("dialog");
const button = (page: Page, name: string | RegExp) => dialog(page).getByRole("button", { name });

test.use({ permissions: ["clipboard-read", "clipboard-write"] });

test("a mailbox, from the page of a site, with all to hand on", async ({ page }) => {
  await visit(page, `${project}/sites/shop`, "anna");
  await page.getByRole("button", { name: "Add a mailbox for it" }).click();
  await expect(dialog(page).getByLabel("Its address")).toBeFocused();
  await expect(dialog(page).getByLabel("Domain")).toHaveValue("annas-tulips.example");
  await page.keyboard.type("tom");
  await expect(dialog(page).getByText("tom@annas-tulips.example is there already.")).toBeVisible();
  await dialog(page).getByLabel("Its address").fill("lea");
  await expect(dialog(page).getByText("lea@annas-tulips.example is free.")).toBeVisible();
  await expectAccessible(page, "the window for a mailbox");
  await page.keyboard.press("Enter");
  await expect(dialog(page).getByRole("img", { name: /^A code for the camera/ })).toBeVisible();
  await expectAccessible(page, "a mailbox that was just made");
  // A click beside it does not take the password away that nobody sees again.
  await page.mouse.click(5, 5);
  await button(page, "Copy all of it, to hand it on").click();
  await expect(button(page, "Copied")).toBeVisible();
  const text = await page.evaluate(() => navigator.clipboard.readText());
  expect(text).toContain("Address: lea@annas-tulips.example\nPassword: kwm4t-8rzh2-vn9qp-d6xre");
  expect(text).toContain("https://webmail.annas-tulips.example/");
  await button(page, "Done").click();
  // One is where one was.
  await expect(page.getByRole("button", { name: "Add a mailbox for it" })).toBeFocused();
  expect(new URL(page.url()).pathname).toBe(`${project}/sites/shop`);
});

test("a domain that is free, up to its order", async ({ page }) => {
  await visit(page, `${project}/domains`, "anna");
  await page.getByRole("button", { name: "Add a domain" }).click();
  await dialog(page).getByLabel("Which one?").fill("tulip-days");
  await button(page, /^tulip-days\.shop/).click();
  await expect(dialog(page).getByText("tulip-days.shop is free")).toBeVisible();
  await expect(dialog(page).getByText("€34.00 a year, tax included")).toBeVisible();
  await expectAccessible(page, "a domain that is free");
  await dialog(page).getByRole("link", { name: "Take it for €34.00" }).click();
  await expect(page.getByRole("heading", { name: "tulip-days.shop" })).toBeVisible();
  await expect(page.getByRole("button", { name: /^Order with obligation to pay/ })).toBeVisible();
  // What was typed is in no address.
  expect(page.url()).not.toContain("tulip-days");
});

test("a domain from elsewhere leads here, or moves here", async ({ page }) => {
  await visit(page, `${project}/domains`, "anna");
  await page.getByRole("button", { name: "Add a domain" }).click();
  await dialog(page).getByLabel("Which one?").fill("https://www.tulip-fair.example/");
  await expect(dialog(page).getByText("Somebody has it already. Is it you?")).toBeVisible();
  await expect(button(page, /We found 5 lines of its DNS/)).toBeEnabled();
  await expectAccessible(page, "a domain that somebody has");
  await dialog(page)
    .getByRole("link", { name: /move it here altogether/ })
    .click();
  await expect(page.getByLabel(/^Code/)).toBeVisible();
  await page.goBack();
  await page.getByRole("button", { name: "Add a domain" }).click();
  await dialog(page).getByLabel("Which one?").fill("tulip-fair.example");
  await button(page, /We found 5 lines of its DNS/).click();
  await expect(dialog(page).getByRole("list", { name: "Name servers" })).toContainText(
    "ns1.nordlicht.example",
  );
  await expectAccessible(page, "a domain that is here now");
  await button(page, "Done").click();
  await expect(page.getByRole("list", { name: "Domains" })).toContainText("tulip-fair.example");
});

test("a database, with the keyboard alone", async ({ page }) => {
  await visit(page, `${project}/databases`, "anna");
  await page.getByRole("button", { name: "Add a database" }).focus();
  await page.keyboard.press("Enter");
  await expect(dialog(page).getByLabel("What is it for?")).toBeFocused();
  await page.keyboard.type("Newsletter 2027");
  await expect(dialog(page).getByText("annas-tulips_newsletter_2027")).toBeVisible();
  await page.keyboard.press("Tab");
  await page.keyboard.press("ArrowRight");
  await expect(dialog(page).getByRole("radio", { name: "PostgreSQL" })).toBeChecked();
  await expectAccessible(page, "the window for a database");
  await page.keyboard.press("Enter");
  await expect(dialog(page).getByRole("status", { name: "Its password" })).toBeVisible();
  await expect(dialog(page).getByLabel("What an app asks for")).toContainText(
    "annas-tulips_newsletter_2027_app",
  );
  await expectAccessible(page, "a database that was just made");
  await page.keyboard.press("Escape");
  await expect(dialog(page)).toBeHidden();
  await expect(page.getByRole("button", { name: "Add a database" })).toBeFocused();
});

test.describe("on a phone", () => {
  test.use({ viewport: { width: 360, height: 640 }, hasTouch: true, isMobile: true });

  test("each window fits, and its end can be reached", async ({ page }) => {
    for (const [section, open, field, typed, go] of [
      ["email", "Add a mailbox", "Its address", "lea", "Add it"],
      ["databases", "Add a database", "What is it for?", "letters", "Add it"],
      ["domains", "Add a domain", "Which one?", "tulip-fair.example", /We found 5 lines/],
    ] as const) {
      await visit(page, `${project}/${section}`, "anna");
      await page.getByRole("button", { name: open }).tap();
      await dialog(page).getByLabel(field).fill(typed);
      await button(page, go).tap();
      await expect(button(page, "Done")).toBeVisible();
      const wide = await dialog(page).evaluate((d) => d.scrollWidth - d.clientWidth);
      expect(wide, `${section} is wider than its window`).toBe(0);
      await button(page, "Done").tap();
      await expect(dialog(page)).toBeHidden();
    }
  });
});
