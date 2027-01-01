// SPDX-License-Identifier: AGPL-3.0-only

import { type Browser, expect, type Page } from "@playwright/test";
import { expectAccessible } from "./accessible.ts";
import { confirmed } from "./newcomer.ts";
import { addVirtualAuthenticator } from "./passkey.ts";
import { settings } from "./settings.ts";

export interface Host {
  email: string;
  phone: string;
  /** What the seller's page does not know yet. */
  street?: string;
  postcode?: string;
  city?: string;
  country?: string;
}

/**
 * Says and publishes what a shop cannot do without, and opens it (ADR-0051). Without an address of
 * its own, the panel does not let anybody do so: then force opens it on the server.
 */
export async function openShop(page: Page, host: Host, force?: () => void) {
  await sayWhoSells(page, host);
  await publishTexts(page);
  await openTheShop(page, force);
}

/** Says who sells, and how they stand with the tax office. */
export async function sayWhoSells(page: Page, host: Host) {
  await page.goto("/console/sales/seller");
  const seller = page.getByRole("form", { name: "Who sells" });
  if (host.street) await seller.getByLabel("Street and number").fill(host.street);
  if (host.postcode) await seller.getByLabel("Postcode").fill(host.postcode);
  if (host.city) await seller.getByLabel("City").fill(host.city);
  if (host.country) await seller.getByLabel("Country").selectOption({ label: host.country });
  await seller.getByLabel("Email").fill(host.email);
  await seller.getByLabel("Phone").fill(host.phone);
  await confirmed(
    page,
    () => seller.getByRole("button", { name: "Save who sells" }).click(),
    page.getByText("Saved.", { exact: true }),
  );
  await page.goto("/console/sales/taxes");
  await page.getByRole("button", { name: /^(Say it|Change… At home)$/ }).click();
  const office = page.getByRole("dialog", { name: "How you stand with the tax office" });
  await expect(office.getByRole("radio", { name: "I charge tax" })).toBeChecked();
  await office.getByRole("button", { name: "Save", exact: true }).click();
  await expect(office).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Change… At home" })).toBeVisible();
}

/** Publishes the texts that a shop needs. */
export async function publishTexts(page: Page) {
  await page.goto("/console/sales/terms");
  const text = page.getByRole("form", { name: "New text" });
  const published = (name: string) =>
    page.getByRole("button", { name: `Read version 1 of ${name}` });
  const add = page.getByRole("button", { name: "Add a text" });
  await expect(add).toBeVisible();
  if ((await published("Terms of service").count()) > 0) {
    // It was written before texts said what they are.
    await page.getByRole("button", { name: "What it is: Terms of service" }).click();
    const what = page.getByRole("form", { name: "What Terms of service is" });
    await what.getByLabel("What it is").selectOption({ label: "Terms of service" });
    await page.getByRole("dialog").getByRole("button", { name: "Save" }).click();
    await expect(what).toHaveCount(0);
  }
  for (const [what, name] of [
    ["Terms of service", "Terms of service"],
    ["Privacy notice", "Privacy notice"],
    ["Who you are", "Imprint"],
  ] as const) {
    if ((await published(name).count()) > 0) continue;
    await add.click();
    await text.getByLabel("What it is").selectOption({ label: what });
    await text.getByLabel("Name", { exact: true }).fill(name);
    await text.getByLabel("Text", { exact: true }).fill(`# ${name}\n\nBe **kind**.`);
    const asks = text.getByLabel("Ask customers to agree");
    await asks.setChecked(what === "Terms of service");
    await text.getByRole("button", { name: "Publish" }).click();
    await expect(published(name)).toBeVisible();
  }
  const withdrawal = "Withdrawal within 14 days";
  await add.click();
  await text.getByLabel("What it is").selectOption({ label: withdrawal });
  await text.getByRole("button", { name: "Begin with the EU's model text" }).click();
  await expect(text.getByLabel("Text in German")).toHaveValue(/Widerruf/);
  await text.getByLabel("Ask customers to agree").uncheck();
  await text.getByRole("button", { name: "Publish" }).click();
  await expect(published(withdrawal)).toBeVisible();
}

/** Opens the shop, which has all that it needs, or all but an address of the panel. */
export async function openTheShop(page: Page, force?: () => void, ofReseller = false) {
  // The server gets ready for sites that nobody made yet, if it is not. If a source of packages
  // fails, it tries again.
  const server = page.getByRole("listitem").filter({ hasText: "A server that is ready" });
  const open = page.getByRole("button", { name: "Open the shop…" });
  await expect(async () => {
    await page.goto("/console/sales/shop");
    await expect(
      page.getByText(
        force ? /^One thing is missing before it can open\./ : /^All is there that it needs\./,
      ),
    ).toBeVisible({ timeout: 5_000 });
    // For a reseller, that is up to the host.
    if (ofReseller) return expect(server).toHaveCount(0);
    await expect(server).toContainText("Good: ", { timeout: 1_000 });
  }).toPass({ timeout: 10 * 60_000, intervals: [2_000] });
  if (!force) {
    await open.click();
    await page.getByRole("dialog").getByRole("button", { name: "Open the shop" }).click();
    await expect(page.getByText(/^Everybody can order at /)).toBeVisible();
    return;
  }
  await expect(page.getByText("The panel has no address with https yet.")).toBeVisible();
  await expect(open).toBeDisabled();
  force();
  await page.reload();
  await expect(page.getByText(/^It is open, and something is missing by now/)).toBeVisible();
}

export async function closeShop(page: Page) {
  await page.goto("/console/sales/shop");
  await page.getByRole("button", { name: "Close the shop…" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Close the shop" }).click();
  await expect(page.getByRole("button", { name: "Open the shop…" })).toBeVisible();
}

/** A browser of somebody who has never been here, at the address of the panel or of a brand. */
export async function stranger(browser: Browser, at = settings.baseURL): Promise<Page> {
  const context = await browser.newContext({ baseURL: at });
  const page = await context.newPage();
  await addVirtualAuthenticator(page);
  return page;
}

export interface Order {
  product: string;
  name: string;
  email: string;
  begins: "With WordPress" | "Empty";
  domain: string;
  card: string;
}

/** Orders a product that comes without a website, up to the click on the button. */
export async function orderNoSite(page: Page, o: Omit<Order, "begins" | "domain">) {
  await page.goto("/store?language=en");
  await page.getByRole("link", { name: `Order ${o.product}`, exact: true }).click();
  await fillIn(page, o);
}

/** Fills in the order page and pays by card, up to the click on the button. */
export async function place(
  page: Page,
  o: Order,
  look?: (page: Page, name: string) => Promise<void>,
) {
  await page.goto("/store?language=en");
  await look?.(page, "what is on sale");
  await page.getByRole("link", { name: `Order ${o.product}`, exact: true }).click();
  await page.getByRole("radio", { name: o.begins }).check();
  await page.getByLabel("Your domain, if you have one").fill(o.domain);
  await fillIn(page, o, look);
}

/** Orders a product at whoever takes nothing but transfers, up to the click on the button. */
export async function orderByTransfer(page: Page, o: Omit<Order, "card">) {
  await page.goto("/store?language=en");
  await page.getByRole("link", { name: `Order ${o.product}`, exact: true }).click();
  await page.getByRole("radio", { name: o.begins }).check();
  await fillIn(page, { ...o, card: "" });
}

/** Enters a card into the payment service's own fields. */
export async function enterCard(page: Page, number: string) {
  const fields = page.frameLocator('iframe[title="Secure payment input frame"]');
  await fields.getByRole("textbox").fill(number);
}

/** Says who orders, enters the card, agrees to all, and clicks on the button. */
async function fillIn(
  page: Page,
  o: Omit<Order, "begins" | "domain">,
  look?: (page: Page, name: string) => Promise<void>,
) {
  await page.getByLabel("Email address").fill(o.email);
  await page.getByLabel("First and last name").fill(o.name);
  await page.getByLabel("Street and number").fill("Blumenweg 3");
  await page.getByLabel("Postcode").fill("80331");
  await page.getByLabel("City", { exact: true }).fill("München");
  if (o.card) await enterCard(page, o.card);
  await look?.(page, "the page for an order");
  const ticks = page.getByRole("checkbox", { name: /^(I (agree|ask)|As the holder)/ });
  for (const box of await ticks.all()) {
    await box.check();
  }
  await page.getByRole("button", { name: "Order with obligation to pay" }).click();
}

/** Finds a domain in the shop, and orders it together with hosting (ADR-0053). */
export async function placeWithDomain(
  page: Page,
  o: Order & { phone: string },
  look?: (page: Page, name: string) => Promise<void>,
) {
  await page.goto("/store?language=en");
  await page.getByRole("link", { name: "Domains", exact: true }).click();
  const text = page.getByLabel("The name that you want");
  await text.fill(o.domain);
  await text.press("Enter");
  await page.getByRole("button", { name: `Choose: ${o.domain}` }).click();
  await look?.(page, "finding a domain");
  await page.getByRole("link", { name: `Take it with ${o.product}` }).click();
  await page.getByRole("radio", { name: o.begins }).check();
  await page.getByLabel("Telephone number").fill(o.phone);
  await fillIn(page, o, look);
}

/** An order is accepted, and what it has is being made, or there already. */
export const isAccepted = (page: Page) =>
  expect(page.getByRole("heading", { level: 1 })).toHaveText(
    /^(Thank you\. It is being made|Your site is there|Thank you for your order)$/,
  );

/** The number of the order at whose page somebody is. */
export const numberOf = async (page: Page) =>
  /[2-9A-Z]{4}-[2-9A-Z]{4}/.exec(await page.title())?.[0] ?? "none";

/**
 * Orders something in the shop and pays it by card. Returns the number of the order, how many
 * seconds after the click on the button its site was there, and where.
 */
export async function order(
  page: Page,
  o: Order,
  look?: (page: Page, name: string) => Promise<void>,
) {
  await place(page, o, look);
  const began = Date.now();
  await isAccepted(page);
  const number = await numberOf(page);
  await look?.(page, "an accepted order");
  const site = page.getByRole("link", { name: "Open your site" });
  await expect(site).toBeVisible({ timeout: 3 * 60_000 });
  const seconds = Math.round((Date.now() - began) / 100) / 10;
  await look?.(page, "a site that is there");
  return { number, seconds, host: new URL((await site.getAttribute("href")) ?? "").host };
}

/** Withdraws from the one thing that somebody has, in the panel, as its page is open. */
export async function withdrawInPanel(on: Page) {
  await on.getByRole("button", { name: /^End it…: / }).click();
  await on.getByRole("button", { name: /^Withdraw from it/ }).click();
  await expectAccessible(on, "one thing that somebody has");
  await on.getByRole("button", { name: "Confirm withdrawal" }).click();
  await expect(on.getByRole("heading", { name: "Nothing now" })).toBeVisible();
}

/** Withdraws from an order without signing in. */
export async function withdraw(
  page: Page,
  o: { number: string; name: string; email: string },
  look?: (page: Page, name: string) => Promise<void>,
) {
  await page.goto("/store?language=en");
  await page.getByRole("link", { name: "Withdraw from contract here" }).click();
  await page.getByLabel("Your name").fill(o.name);
  await page.getByLabel("The contract").fill(`Order ${o.number}`);
  await page.getByLabel("Email address for the receipt").fill(o.email);
  await look?.(page, "the page to withdraw");
  await page.getByRole("button", { name: "Confirm withdrawal" }).click();
  await expect(page.getByText("Your withdrawal has arrived")).toBeVisible();
}
