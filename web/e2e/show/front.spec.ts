// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Page, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { visit } from "../lib/show.ts";

const button = (page: Page, name: string | RegExp) => page.getByRole("button", { name });
const part = (page: Page, name: string) => page.getByRole("region", { name, exact: true });

test("from the shop to one's own site", async ({ page }) => {
  await visit(page, "/store", "mara");
  await page.getByText("By the year").click();
  await expect(page.getByText("€120.00")).toBeVisible();
  await page.getByText("By the month").click();
  await page.getByLabel("The name that you want").fill("annas-tulips");
  await button(page, "Look").click();
  await button(page, "Choose: annas-tulips.example").click();
  await expectAccessible(page, "a name that is free");
  await page.getByRole("link", { name: "Medium" }).click();

  await expect(page.getByRole("heading", { name: "Order Medium" })).toBeVisible();
  const sum = page.getByRole("complementary", { name: "Sum" });
  await expect(sum).toContainText("€20.90");
  await sum.getByText("By the year").click();
  await expect(sum).toContainText("€128.90");
  await sum.getByText("By the month").click();
  await sum.getByText("I have a voucher").click();
  await sum.getByLabel("Voucher").fill("welcome");
  await button(page, "Use it").click();
  await expect(sum).toContainText("The voucher WELCOME holds.");
  await expect(sum).toContainText("€14.90");

  // All that is missing is marked, and the first of it has the focus.
  await button(page, "Order with obligation to pay").click();
  await expect(page.getByLabel("Email address")).toBeFocused();
  await expectAccessible(page, "an order with fields that are missing");
  const you = part(page, "Who you are");
  await you.getByLabel("Email address").fill("mara@lindqvist.example");
  await you.getByLabel("First and last name").fill("Mara Lindqvist");
  await you.getByLabel("Street and number").fill("Hafenstraße 9");
  await you.getByLabel("Postcode").fill("20457");
  await you.getByLabel("City").fill("Hamburg");
  await you.getByLabel("Telephone number").fill("+49 40 555 0100");
  const order = part(page, "Your order");
  for (const tick of await order.getByRole("checkbox").all()) await tick.check();
  // What the law wants stands right above the button.
  await expect(order.getByRole("list", { name: "Your order" })).toContainText("To pay now: €14.90");
  // The postcode can decide about the tax, so the price is worked out again.
  await expect(sum).toHaveAttribute("aria-busy", "false");
  await button(page, "Order with obligation to pay").click();

  await expect(page.getByRole("heading", { name: "Thank you. It is being made" })).toBeVisible();
  await expect(button(page, "Set up my access")).toBeVisible();
  await expect(page).toHaveURL(/\/store\/done\/making/);
});

test("the shop on a phone has its ways in a menu, and the sum at the bottom", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await visit(page, "/store/order/medium", "mara");
  const sum = page.getByRole("complementary", { name: "Sum" });
  await expect(sum).toBeInViewport();
  await button(page, "I have a voucher").scrollIntoViewIfNeeded();
  await expect(sum).toBeInViewport();
  await button(page, "Menu").click();
  await page.getByRole("menuitem", { name: "Deutsch" }).click();
  await expect(page.getByRole("heading", { name: "Medium bestellen" })).toBeVisible();
  await button(page, "Menü").click();
  await page.getByRole("menuitem", { name: "Hilfe" }).click();
  await expect(page.getByRole("heading", { name: "Hilfe", level: 1 })).toBeVisible();
});

test("a bill is paid by its link, with the ways that the law wants at its foot", async ({
  page,
}) => {
  await visit(page, "/pay/k7Qm", "mara");
  await expect(page.getByText("€21.80", { exact: true })).toBeVisible();
  await expect(button(page, "Pay €21.80")).toBeVisible();
  const foot = page.getByRole("contentinfo");
  for (const name of [
    "Who we are",
    "Privacy",
    "Cancel a contract",
    "Withdraw from contract here",
  ]) {
    await expect(foot.getByRole("link", { name })).toBeVisible();
  }
});

test("whoever has lost their passkeys gets a link, in their language", async ({ page }) => {
  await visit(page, "/sign-in", "mara");
  await expect(page.getByRole("heading", { name: "Good to see you" })).toBeVisible();
  await page.getByText("What is a passkey?").click();
  await expect(page.getByText(/there is no password to forget/)).toBeVisible();
  await expectAccessible(page, "signing in, with what a passkey is");
  await button(page, "Deutsch").click();
  await page.getByRole("link", { name: "Ich habe meine Passkeys verloren" }).click();
  await expect(page.getByRole("heading", { name: "Passkeys verloren?" })).toBeVisible();
  await expect(page.locator("html")).toHaveAttribute("lang", "de");
  await page.getByLabel("E-Mail-Adresse").fill("anna@annas-tulips.example");
  await button(page, "Link zusenden").click();
  await expect(page.getByRole("heading", { name: "Sehen Sie in Ihre E-Mails" })).toBeVisible();
  await expect(page.getByRole("status")).toContainText("anna@annas-tulips.example");
  await expectAccessible(page, "a link is on its way");
  // The link itself keeps what is behind its #, whatever the language.
  await visit(page, "/recover#token=lost", "mara");
  await button(page, "Deutsch").click();
  await expect(page.getByRole("heading", { name: "Neuen Passkey erstellen" })).toBeVisible();
  await expect(page).toHaveURL(/language=de#token=lost$/);
});

test("an invitation says what somebody can do there, before they say yes", async ({ page }) => {
  await visit(page, "/invite#token=project", "mara");
  await expect(page.getByRole("heading", { name: "Anna Berger asks you in" })).toBeVisible();
  const can = page.getByRole("list", { name: "What you can do there" });
  await expect(can.getByRole("listitem")).toHaveCount(3);
  await expect(can).toContainText("You cannot: See and pay the bills");
  // One button has to do with passkeys: that is how the browser tests find it.
  await expect(page.getByRole("button", { name: /passkey/ })).toHaveCount(1);
  await expect(page.getByText("mara@lindqvist.example")).toHaveCount(1);
});

test("a contract is ended with what the law asks for, and nothing else", async ({ page }) => {
  await visit(page, "/sign-in", "mara");
  await page
    .getByRole("contentinfo")
    .getByRole("link", { name: "Cancel a contract", exact: true })
    .click();
  const form = page.getByRole("form", { name: "Cancel contracts here" });
  await form.getByRole("button", { name: "Cancel now" }).click();
  await expect(form.getByText("Say which contract you mean.")).toBeVisible();
  await form.getByText("Extraordinary").click();
  await expect(form.getByLabel("Reason")).toBeVisible();
  await expectAccessible(page, "ending a contract for a good cause");
});
