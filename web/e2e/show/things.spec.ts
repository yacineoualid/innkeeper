// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Page, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { visit } from "../lib/show.ts";

/** What a customer has, and what one does with one of it: mailboxes and domains (ADR-0082). */
const project = "/panel/projects/annas-tulips";
const at = (page: Page) => decodeURIComponent(new URL(page.url()).pathname).slice(project.length);
const hello = "hello@annas-tulips.example";
const domain = "annas-tulips.example";

test("a mailbox opens beside the list, and the keyboard goes in and out of it", async ({
  page,
}) => {
  await visit(page, `${project}/email`, "anna");
  const link = page.getByRole("link", { name: hello, exact: true });
  await link.focus();
  await page.keyboard.press("Enter");
  const side = page.getByRole("dialog", { name: hello });
  await expect(side).toBeVisible();
  // It has an address, which one can keep or send to somebody.
  expect(at(page)).toBe(`/email/${hello}`);
  await expect(side.getByRole("list", { name: `Passwords of ${hello}` })).toContainText(
    "Anna's iPhone",
  );
  await expectAccessible(page, "a mailbox at the side");
  await page.keyboard.press("Escape");
  await expect(side).toBeHidden();
  await expect(link).toBeFocused();
  expect(at(page)).toBe("/email");
  // The browser's own buttons do the same.
  await page.goBack();
  await expect(side).toBeVisible();
  await page.goBack();
  await expect(side).toBeHidden();
});

test("a domain in words, changed, and saved", async ({ page }) => {
  await visit(page, `${project}/domains`, "anna");
  await page.getByRole("link", { name: domain, exact: true }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(domain);
  await expect(page.getByRole("list", { name: "Mail", exact: true })).toContainText(
    "This server and Mailchimp",
  );
  const yours = page.getByRole("list", { name: "Yours" });
  await page.getByRole("button", { name: `Change till.${domain}` }).click();
  await page.getByLabel("IPv4 address").fill("203.0.113.90");
  await page.getByRole("dialog").getByRole("button", { name: "Change", exact: true }).click();
  await expect(yours).toContainText("Another server, 203.0.113.90");
  // Whoever goes on is asked first.
  await page.getByRole("link", { name: "Its mail" }).click();
  await page.getByRole("button", { name: "Stay here" }).click();
  await page.getByRole("region", { name: "Changes" }).getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("list", { name: "Changed lately" })).toContainText(
    `till.${domain} changed`,
  );
  await page.getByText("As records", { exact: true }).click();
  await expect(page.getByRole("table", { name: `Records of ${domain}` })).toContainText(
    "203.0.113.90",
  );
  await expectAccessible(page, "the records of a domain");
  await page.getByRole("link", { name: "Its mail" }).click();
  await expect(page.getByRole("link", { name: "Email", exact: true }).last()).toBeVisible();
  expect(at(page)).toBe(`/email/${domain}`);
});

test("an old address of a domain leads to its page", async ({ page }) => {
  await visit(page, `/panel/domains/annas-tulips/o-${domain}`, "anna");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(domain);
  expect(at(page)).toBe(`/domains/${domain}`);
  await page.getByRole("button", { name: "Move it away…" }).click();
  await expect(page.getByText("It is locked: nobody can move it away.")).toBeVisible();
  await expectAccessible(page, "how a domain moves away");
});

test.describe("on a phone", () => {
  test.use({ viewport: { width: 360, height: 640 }, hasTouch: true, isMobile: true });

  test("a mailbox is a page of its own, and its end can be reached", async ({ page }) => {
    await visit(page, `${project}/email/${hello}`, "anna");
    const side = page.getByRole("dialog", { name: hello });
    await expect(side).toBeVisible();
    const box = await side.boundingBox();
    expect([box?.x, box?.width]).toEqual([0, 360]);
    const last = side.getByRole("button", { name: "Remove this mailbox…" });
    await last.scrollIntoViewIfNeeded();
    await expect(last).toBeInViewport();
    await side.getByRole("button", { name: "Close" }).click();
    await expect(side).toBeHidden();
    await expect(page.getByRole("link", { name: hello, exact: true })).toBeVisible();
  });

  test("nothing of a domain is wider than the screen", async ({ page }) => {
    await visit(page, `${project}/domains/${domain}`, "anna");
    for (const view of ["In words", "As records"]) {
      await page.getByText(view, { exact: true }).click();
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth - innerWidth),
        view,
      ).toBe(0);
    }
  });
});
