// SPDX-License-Identifier: AGPL-3.0-only

import { expect, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { openProduct, orderRows } from "../lib/sells.ts";
import { visit } from "../lib/show.ts";

/** What the host sells, and what was ordered (ADR-0084). */

test("an order that waits: why, and both ways to decide", async ({ page }) => {
  await visit(page, "/console/sales/orders", "jonas");
  const waits = page.getByRole("region", { name: "Needs you" });
  await expect(waits).toContainText("Theo Marsh wants Medium");
  await expect(waits.getByRole("listitem")).toHaveCount(2);
  await expect(orderRows(page)).toHaveCount(4);
  await waits.getByRole("button", { name: /^Refuse it…/ }).click();
  const refuse = page.getByRole("dialog", { name: /^Refuse the order / });
  await expect(refuse.getByRole("checkbox")).toHaveCount(3);
  await expectAccessible(page, "the window that refuses an order");
  await page.keyboard.press("Escape");
  await waits.getByRole("button", { name: /^Accept it/ }).click();
  await expect(page.getByText(/is accepted, and goes on as any other\.$/)).toBeVisible();
  await expect(waits).toHaveCount(0);
  await expect(orderRows(page)).toHaveCount(5);
});

test("how the shop works, and what it needs", async ({ page }) => {
  await visit(page, "/console/sales/shop", "jonas");
  await expect(page.getByRole("link", { name: "To the orders" })).toBeVisible();
  await page.getByText("All of it is there. Show it").click();
  const needs = page.getByRole("list", { name: "What a shop needs" });
  await expect(needs.getByRole("listitem")).toHaveCount(9);
  await page.getByRole("button", { name: /^Change… Which first orders/ }).click();
  await expectAccessible(page, "the window about first orders");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Close the shop…" }).click();
  await expect(page.getByRole("dialog", { name: "Close the shop?" })).toBeVisible();
  await expectAccessible(page, "the window that closes the shop");
});

test("the products, and the page of one", async ({ page }) => {
  await visit(page, "/console/sales", "jonas");
  await page.getByRole("group", { name: "Which products" }).getByText("Extras").click();
  const table = page.getByRole("table", { name: "Products" });
  await expect(table.getByRole("link")).toHaveCount(1);
  await openProduct(page, "Medium");
  await expect(page.getByText("€867.23")).toBeVisible();
  await page.getByRole("button", { name: "Change the prices" }).click();
  await expectAccessible(page, "the window with the prices of a product");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Earlier prices" }).click();
  await page.getByRole("button", { name: /^Change it for them…/ }).click();
  await expectAccessible(page, "the window with earlier prices");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Change the words" }).click();
  await expect(page.getByLabel("Name in German")).toHaveValue("Medium");
  await expectAccessible(page, "the window with what people read");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Give it to somebody…" }).click();
  const whom = page.getByRole("dialog", { name: "Who gets Medium?" });
  await whom.getByLabel("Customer", { exact: true }).fill("yoga");
  await whom.getByRole("link", { name: "Northside Yoga" }).click();
  await expect(page.getByRole("form", { name: "Give them a product" })).toBeVisible();
});

test("makes a voucher from the field that finds all", async ({ page }) => {
  await visit(page, "/console", "jonas");
  await page.keyboard.press("Control+k");
  await page.keyboard.type("voucher");
  await page.getByRole("option", { name: /Make a voucher/ }).click();
  const form = page.getByRole("form", { name: "New voucher" });
  await form.getByText("Limits and a note").click();
  await expectAccessible(page, "the window that makes a voucher");
  await page.keyboard.press("Escape");
  await expect(page.getByRole("list", { name: "Vouchers", exact: true })).toContainText("HELLO20");
});

test("the domains that are sold, and with whom", async ({ page }) => {
  await visit(page, "/console/sales/domains", "jonas");
  await expect(page.getByText("You sell them with Openprovider.")).toBeVisible();
  await expect(page.getByRole("switch", { name: "On sale", checked: true })).toHaveCount(3);
  await page.getByRole("button", { name: "Connect OpenSRS…" }).click();
  await expectAccessible(page, "the window that connects a registrar");
});
