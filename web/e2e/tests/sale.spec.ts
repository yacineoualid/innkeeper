// SPDX-License-Identifier: AGPL-3.0-only

import { execFileSync } from "node:child_process";
import { appendFileSync, mkdtempSync } from "node:fs";
import { readFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { type Browser, expect, type Locator, type Page, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { accept, confirmed, firstAdministrator, wizard } from "../lib/newcomer.ts";
import { card, entry, openSection } from "../lib/panel.ts";
import { addVirtualAuthenticator } from "../lib/passkey.ts";
import { settings } from "../lib/settings.ts";
import {
  enterCard,
  numberOf,
  openTheShop,
  order,
  orderByTransfer,
  orderNoSite,
  publishTexts,
  sayWhoSells,
  stranger,
} from "../lib/shop.ts";
import { canCheckSystem, systemCheck, systemCheckFor } from "../lib/system.ts";

// The exit check of P3 (docs/p3-plan.md, ADR-0058): a new server sells hosting to a stranger, as the
// guide has it (docs/admin/first-sale.md). Then it goes on as a host's month does: the customer asks
// something, their next bill comes and is not paid, the project is suspended, they pay, and it goes
// on. The numbers have to say all of that. Then the host gets a second brand (ADR-0067), whose
// customers must find nothing of the first. Then somebody buys a plan for resellers and has
// customers of their own (ADR-0068), another firm sells beside the first, and at last the reseller
// does (ADR-0069), here and in a WHMCS of her own. In the end, the host reads the database of a
// WHMCS that is to be left (ADR-0070). It needs a new server of its own, and its setup link.
// The payment service, the relay, the bucket and the DNS are made up, as in the other checks.

const host = {
  name: "Ada Hosting GmbH",
  email: "hello@ada.example",
  phone: "+49 30 123456",
  street: "Musterstraße 1",
  postcode: "10115",
  city: "Berlin",
  country: "Germany",
};
const product = "Small hosting";
const sites = "sites.hosted.iktest";
const tilda = { name: "Tilda Example", email: "tilda@flowers.example" };
/** What the letters to customers come from. */
const from = `From: ${host.name} <panel@innkeeper.test>`;
/** A second brand of the host, and who buys there. */
const blue = {
  name: "Blue Harbour Hosting",
  host: "panel.blue.iktest",
  email: "hello@blue.example",
  sender: "noreply@blue.example",
  names: ["ns1.blue.iktest", "ns2.blue.iktest"],
  colour: "#1A5FB4",
};
const flora = { name: "Flora Example", email: "flora@petals.example", domain: "petals.iktest" };
/** Who buys a plan for resellers, the name that they take, and their first customer. */
const rosa = { name: "Rosa Example", email: "rosa@atelier.example" };
const studio = {
  name: "Studio Rosa",
  host: "panel.studio.iktest",
  email: "hello@studio.iktest",
  sender: "noreply@studio.iktest",
  names: ["ns1.studio.iktest", "ns2.studio.iktest"],
  colour: "#7A1F5C",
};
const carl = {
  name: "Carl Example",
  company: "Carl's Coffee",
  email: "carl@coffee.example",
  project: "carlscoffee",
  domains: ["coffee.iktest", "beans.iktest"],
};
/** Another firm of the host, and who buys from it. */
const green = {
  name: "Green Island Hosting",
  legal: "Green Island Hosting Ltd",
  host: "panel.green.iktest",
  email: "hello@green.example",
  iban: "IE29AIBK93115212345678",
};
const ina = { name: "Ina Example", email: "ina@isles.example" };
/** Rosa as a firm, and who buys from her. */
const atelier = {
  legal: "Rosa Example, Webdesign",
  phone: "+353 1 555 0177",
  iban: "IE64IRCE92050112345678",
  sites: "sites.studio.iktest",
};
const nora = { name: "Nora Example", email: "nora@violin.example" };
/** What somebody orders in Rosa's WHMCS. */
const shoes = { domain: "shoes.iktest", name: "John O'Neill" };
/** How long a sale may take, from the click on the button to a website that answers. */
const mostSeconds = 60;
/** The scripts on the server want a project's name. What they do before there is one has none. */
const nobody = ["nobody", "1"] as const;

/** The time that each part took. */
interface Part {
  name: string;
  seconds: number;
}
const clock = (seconds: number) => `${Math.floor(seconds / 60)} min ${Math.round(seconds % 60)} s`;
function report(head: string, parts: Part[], more: string[] = []) {
  const lines = [
    `| ${head} | Time |`,
    "|---|---|",
    ...parts.map((p) => `| ${p.name} | ${clock(p.seconds)} |`),
    ...more,
    "",
  ].join("\n");
  console.log(`\n${lines}`);
  if (settings.exitReport) appendFileSync(settings.exitReport, `${lines}\n`);
}

test.describe.configure({ mode: "serial" });

/** The host's browser and the customer's: both stay signed in. */
let page: Page;
let buyer: Page;
/** That of whoever is a reseller here, and the project of her first customer with its user ID. */
let rosas: Page | undefined;
let carls: readonly [string, string] | undefined;
/** What was sold: the project, its user ID on the server, and where its site is. */
let sold: { project: string; uid: string; site: string } | undefined;

test.beforeAll(async ({ browser }) => {
  page = await (await browser.newContext()).newPage();
});

test("a new server sells hosting to a stranger, whose website is there at once", async ({
  browser,
}) => {
  test.skip(
    settings.setupURL === "" || !canCheckSystem,
    "IK_SETUP_URL or IK_SYSTEM_CHECK is not set",
  );
  test.setTimeout(45 * 60_000);
  // A bucket at another provider.
  systemCheck("bucket-start", ...nobody);

  const parts: Part[] = [];
  if (settings.installSeconds > 0) {
    parts.push({ name: "1. The installer", seconds: settings.installSeconds });
  }
  let begun = Date.now();
  const done = (name: string) => {
    parts.push({ name, seconds: (Date.now() - begun) / 1000 });
    begun = Date.now();
  };

  await addVirtualAuthenticator(page);
  await firstAdministrator(page);
  await wizard(page, {
    model: "Shared hosting",
    hostName: "host1.example.com",
    business: {
      name: host.name,
      address: `${host.street}, ${host.postcode} ${host.city}`,
      country: "DE",
      currency: "EUR",
    },
    relay: {
      host: "mail.innkeeper.test",
      port: "2587",
      sender: "panel@innkeeper.test",
      user: "panel",
      password: "pw-of-the-relay-4711",
    },
    bucket: {
      endpoint: "https://s3.innkeeper.test:7443",
      name: "keeps",
      keyId: "keeper",
      key: "key-of-the-bucket-4711",
    },
  });
  done("1. The setup, with a relay for emails and a bucket for backups");

  await addressesForNewSites();
  done("2. A domain for the addresses of new sites");

  await planAndProduct();
  done("3. A plan and a product");

  await sayWhoSells(page, host);
  done("4. Who sells, and the taxes");

  await publishTexts(page);
  done("5. The texts");

  await waysToBePaid();
  done("6. Stripe, and bills and reminders that come by themselves");

  // The server gets ready for sites that nobody made yet.
  await openTheShop(page);
  done("7. The shop is open");

  buyer = await stranger(browser);
  const placed = await order(buyer, {
    ...tilda,
    product,
    begins: "With WordPress",
    domain: "",
    card: "4242 4242 4242 4242",
  });
  done("8. A stranger finds it, orders it and pays by card, and has a website");

  expect(placed.host).toMatch(new RegExp(`^[a-z0-9-]+\\.${sites.replaceAll(".", "\\.")}$`));
  systemCheck("shop-site", ...nobody, placed.host, "5");
  await looksAtTheSite(browser, placed.host);
  const all = parts.reduce((sum, p) => sum + p.seconds, 0);
  report("From an empty server to the first sale", parts, [
    `| **Together** | **${clock(all)}** |`,
    `| Of it, from the click on the button to the website | ${clock(placed.seconds)} |`,
  ]);
  expect(placed.seconds).toBeLessThan(mostSeconds);
  systemCheck(
    "mail",
    ...nobody,
    tilda.email,
    `Your order ${placed.number} at ${host.name}`,
    from,
    "Price: €6.50 a month, with 19% VAT.",
    "Attachment: Withdrawal-within-14-days.pdf",
  );

  // Her account comes after it, on the same page.
  await buyer.getByRole("button", { name: "Set up my access" }).click();
  await buyer.getByRole("button", { name: /passkey/ }).click();
  // The panel's own name begins with "panel", too.
  await expect(buyer).toHaveURL((url) => url.pathname.startsWith("/panel"));
  await expect(buyer.getByText(`Is ${tilda.email} your address?`)).toBeVisible();
  const invited = systemCheck("mail-line", ...nobody, tilda.email, "://", "/invite#");
  await buyer.goto(/\/invite#token=[\w-]+/.exec(invited)?.[0] ?? "none");
  await buyer.getByRole("button", { name: "Yes, it is mine" }).click();
  await expect(buyer.getByText(/is your address now/)).toBeVisible();
  await buyer.goto("/panel");
  await buyer
    .getByRole("list", { name: /projects/i })
    .getByRole("link")
    .click();
  const about = (await buyer.getByText(/ \(UID \d+\)/).textContent()) ?? "";
  const [, project = "none", uid = "0"] = /(\w+) \(UID (\d+)\)/.exec(about) ?? [];
  sold = { project, uid, site: placed.host };
  await openSection(buyer, "Sites");
  await expect(
    buyer.getByRole("list", { name: "Sites" }).getByText("Ready", { exact: true }),
  ).toBeVisible();

  // The host has nothing to do for it, and sees it.
  await page.goto("/console/sales/shop");
  const orders = page.getByRole("list", { name: "Orders", exact: true }).getByRole("listitem");
  await expect(orders).toHaveCount(1);
  await expect(orders).toContainText(tilda.name);
});

test("a month later the bill is not paid, the project is suspended, and it goes on", async () => {
  if (!sold) return test.skip(true, "nothing was sold");
  const { project, uid, site } = sold;
  test.setTimeout(20 * 60_000);

  await asksAndHearsBack();

  // The month is over. The card that she keeps now is refused as soon as it is to pay.
  systemCheck("sale-month", project, uid);
  await buyer.goto("/panel/bills");
  await buyer.getByRole("button", { name: "Choose another one…" }).click();
  await enterCard(buyer, "4000 0000 0000 0341");
  await buyer.getByRole("button", { name: "Agree and save" }).click();
  await expect(buyer.getByRole("heading", { name: "That is saved" })).toBeVisible();

  // Her next bill comes by itself, two weeks before it is to be paid. On that day, the bank says no.
  await innkeeperLooks();
  let number = "";
  await expect(async () => {
    await buyer.goto("/panel/bills");
    const bills = buyer.getByRole("link", { name: /INV-/ });
    await expect(bills).toHaveCount(2, { timeout: 2_000 });
    number = /INV-[\d-]*\d/.exec((await bills.first().textContent()) ?? "")?.[0] ?? "";
  }).toPass({ timeout: 90_000 });
  systemCheck("sale-due", project, uid, number);
  await innkeeperLooks();
  systemCheck("mail", project, uid, tilda.email, `Invoice ${number} could not be paid`, from);

  // Weeks pass. It is suspended by hand here, as Innkeeper does that on some days of the week only.
  systemCheck("late-bill", project, uid, number);
  await page.goto("/console/sales/not-paid");
  const late = page
    .getByRole("list", { name: "Not paid", exact: true })
    .getByRole("listitem")
    .filter({ has: page.getByRole("link", { name: number, exact: true }) });
  await expect(late).toContainText("26 days ago");
  await page.goto("/console/accounts");
  const item = entry(page, "Hosting accounts", project);
  await item.getByRole("button", { name: `Suspend ${project}`, exact: true }).click();
  const why = page.getByRole("form", { name: `Suspend ${project}` });
  await why.getByLabel("Why").fill("They do not pay");
  await why.getByLabel("Write to the customer’s owners").uncheck();
  await confirmed(
    page,
    () => why.getByRole("button", { name: `Suspend ${project}` }).click(),
    item.getByText("Suspended", { exact: true }),
  );
  systemCheck("late-stopped", project, uid, number);
  systemCheck("suspended", project, uid, site, number);
  await page.goto("/console/sales/numbers");
  await expect(fact("Now")).toHaveText("€5.46");
  await expect(fact("Of it is suspended, not paid")).toHaveText("€5.46");
  await expect(page.getByRole("table", { name: "What customers owe" })).toContainText("€6.50");

  // She reads why, pays with a card that works, and it goes on by itself.
  await buyer.goto("/panel/bills");
  await buyer
    .getByRole("link", { name: new RegExp(number) })
    .first()
    .click();
  await buyer.getByRole("link", { name: "Pay in another way" }).click();
  await enterCard(buyer, "4242 4242 4242 4242");
  await buyer.getByRole("button", { name: /^Pay €/ }).click();
  await expect(buyer.getByRole("heading", { name: "Thank you" })).toBeVisible();
  systemCheck("late-runs", project, uid, site, "30");
  systemCheck("mail", project, uid, tilda.email, `It goes on: ${project}`, from);
  systemCheck("sale-even", project, uid);
});

test("the numbers say all that", async () => {
  test.skip(!sold, "nothing was sold");
  await page.goto("/console/sales/numbers");
  await expect(fact("Now")).toHaveText("€5.46");
  await expect(fact("Customers")).toHaveText("1");
  await expect(fact("Of it is suspended, not paid")).toHaveText("€0.00");
  await expect(page.getByText("Every bill is paid.")).toBeVisible();
  await expect(page.getByRole("table", { name: "What each product brings" })).toContainText(
    product,
  );
  // Two bills of €6.50 with their tax came in, whichever months they were in.
  const rows = page.getByRole("table", { name: "Billed, and come in" }).getByRole("row");
  const amounts = async (column: number) => {
    const cells = await rows.locator(`td:nth-of-type(${column})`).allTextContents();
    return cells.reduce((sum, c) => sum + Math.round(Number(c.replace(/[^\d.]/g, "")) * 100), 0);
  };
  await expect(rows.first()).toBeVisible();
  expect(await amounts(1)).toBe(2 * 546);
  expect(await amounts(3)).toBe(2 * 650);

  await page.goto("/console/support/numbers");
  await expect(fact("Tickets")).toHaveText("1");
  await expect(fact("Wait for a first answer")).toHaveText("0");
  await expect(fact("Said that it helped")).toHaveText("100% of 1");
});

test("a second brand sells beside it, and its customers find nothing of the first", async ({
  browser,
}) => {
  if (!sold) return test.skip(true, "nothing was sold");
  test.setTimeout(20 * 60_000);
  const first = new URL(settings.baseURL).host;
  await addBrand();

  buyer = await stranger(browser, `https://${blue.host}`);
  const placed = await order(buyer, {
    ...flora,
    product,
    begins: "With WordPress",
    domain: "",
    card: "4242 4242 4242 4242",
  });
  await buyer.getByRole("button", { name: "Set up my access" }).click();
  await buyer.getByRole("button", { name: /passkey/ }).click();
  await expect(buyer).toHaveURL(`https://${blue.host}/panel`);
  await expect(buyer).toHaveTitle(new RegExp(blue.name));
  await expect(buyer.getByRole("img", { name: blue.name }).first()).toBeVisible();
  const invited = systemCheck("mail-line", ...nobody, flora.email, "://", "/invite#");
  await buyer.goto(/https:\S+\/invite#token=[\w-]+/.exec(invited)?.[0] ?? "none");
  await buyer.getByRole("button", { name: "Yes, it is mine" }).click();
  await expect(buyer.getByText(/is your address now/)).toBeVisible();
  await buyer.goto("/panel");
  await buyer
    .getByRole("list", { name: /projects/i })
    .getByRole("link")
    .click();
  const about = (await buyer.getByText(/ \(UID \d+\)/).textContent()) ?? "";
  const [, project = "none", uid = "0"] = /(\w+) \(UID (\d+)\)/.exec(about) ?? [];
  const theirs = [project, uid] as const;

  // Her domain gets the brand's name servers, and nobody reads the others.
  systemCheck("dns-says", ...theirs, `mail.${flora.domain}`, "A", "198.18.53.55");
  await openSection(buyer, "Domains");
  await buyer.getByRole("button", { name: "Add a domain" }).click();
  await buyer.getByLabel("Domain", { exact: true }).fill(flora.domain);
  await buyer.getByRole("button", { name: "Look for its records" }).click();
  const found = buyer.getByRole("region", { name: `Records of ${flora.domain}` });
  await found.getByRole("button", { name: new RegExp(`^Add ${flora.domain}`) }).click();
  const state = buyer.getByRole("heading", { name: flora.domain, exact: true }).locator("..");
  await expect(state.getByText("Ready", { exact: true })).toBeVisible({ timeout: 4 * 60_000 });
  systemCheck("dns-answers", ...theirs, flora.domain, "NS", ...blue.names.map((n) => `${n}.`));
  for (const [i, name] of blue.names.entries()) {
    await expect(buyer.getByLabel(`Name server ${i + 1}`, { exact: true })).toHaveValue(name);
  }
  systemCheck("dns-lead", ...theirs, flora.domain, ...blue.names);
  await expect(async () => {
    await buyer.getByRole("button", { name: "Look again" }).click();
    await expect(buyer.getByRole("heading", { name: "This domain leads here" })).toBeVisible({
      timeout: 3_000,
    });
  }).toPass({ timeout: 60_000 });

  // She asks something, and reads who answers.
  await asksAndHearsBack("A second website");

  // What a visitor's browser makes of the pages: not only the first moment.
  const visitor = await stranger(browser, `https://${blue.host}`);
  for (const path of ["/", "/store", "/store/help", "/report", "/withdraw", "/sign-in"]) {
    await visitor.goto(path);
    await expect(visitor.locator("main")).toBeVisible();
    await visitor.waitForLoadState("networkidle");
    expect(await visitor.content(), `${path} of ${blue.name}`).not.toContain(first);
    await expect(visitor.getByRole("img", { name: blue.name }).first()).toBeVisible();
  }
  await visitor.context().close();

  systemCheck("brand-pages", ...theirs, blue.host, blue.name, first, host.name);
  systemCheck("brand-pictures", ...theirs, blue.host, planted);
  systemCheck(
    ...["brand-emails", ...theirs, flora.email, `${blue.name} <${blue.sender}>`],
    ...[blue.host, first, host.name, "6"],
  );
  systemCheck("brand-attacks", ...theirs, blue.host, first, "ada@example.com", flora.email);

  // Whoever has to say something about her site finds the brand's page for it.
  await page.goto("/console/accounts");
  const item = entry(page, "Hosting accounts", project);
  await item.getByRole("button", { name: `Suspend ${project}`, exact: true }).click();
  const why = page.getByRole("form", { name: `Suspend ${project}` });
  await why.getByLabel("Why").fill("A try");
  await why.getByLabel("Write to the customer’s owners").uncheck();
  await confirmed(
    page,
    () => why.getByRole("button", { name: `Suspend ${project}` }).click(),
    item.getByText("Suspended", { exact: true }),
  );
  systemCheck("brand-stopped", ...theirs, placed.host, blue.host, first);
});

test("somebody buys a plan for resellers, and has customers under a name of their own", async ({
  browser,
}) => {
  if (!sold) return test.skip(true, "nothing was sold");
  test.setTimeout(20 * 60_000);
  const first = new URL(settings.baseURL).host;
  await sellReselling();

  // Rosa buys it. Two others have ordered with this card today, so the host looks at it first. Then
  // she is a reseller at once.
  const seller = await stranger(browser);
  rosas = seller;
  await orderNoSite(seller, { ...rosa, product: "Reselling", card: "4242 4242 4242 4242" });
  await expect(seller.getByRole("heading", { name: "Your order has arrived" })).toBeVisible();
  const number = await numberOf(seller);
  await page.goto("/console/sales/shop");
  await expect(page.getByRole("list", { name: "Orders that wait for you" })).toContainText(
    "2 others ordered with the same card within a day.",
  );
  const through = page.getByText(/is accepted, and goes on as any other/);
  await confirmed(
    page,
    () => page.getByRole("button", { name: `Accept the order ${number}` }).click(),
    through,
  );
  await seller.reload();
  await expect(seller.getByText(/^You are a reseller now\./)).toBeVisible();
  await seller.getByRole("button", { name: "Set up my access" }).click();
  await seller.getByRole("button", { name: /passkey/ }).click();
  await expect(seller).toHaveURL(/\/console$/);
  await seller.goto(invitationOf(rosa.email));
  await seller.getByRole("button", { name: "Yes, it is mine" }).click();
  await expect(seller.getByText(/is your address now/)).toBeVisible();

  await ownName(seller);
  await seller.goto("/console/plans");
  const plan = seller.getByRole("form", { name: "New plan" });
  await plan.getByLabel("Name", { exact: true }).fill("Coffee house");
  await plan.getByRole("button", { name: "Create plan" }).click();
  await expect(entry(seller, "Plans", "Coffee house")).toBeVisible();

  // Her first customer, with a project that has her plan.
  await seller.goto("/console/customers");
  const customer = card(seller, "New customer");
  await customer.getByLabel("Name", { exact: true }).fill(carl.company);
  await customer.getByLabel("Owner's email address").fill(carl.email);
  await confirmed(
    seller,
    () => customer.getByRole("button", { name: "Add customer" }).click(),
    customer.getByText(/An email with a link goes to/),
  );
  await entry(seller, "Customers", carl.company).getByRole("link").first().click();
  await seller.getByLabel("New project").fill(carl.project);
  await seller.getByLabel("Plan", { exact: true }).selectOption({ label: "Coffee house" });
  await seller.getByRole("button", { name: "Create project" }).click();
  await expect(entry(seller, "Projects", carl.project)).toBeVisible();

  // Carl knows her, and nobody else.
  const invitation = invitationOf(carl.email);
  expect(new URL(invitation).host).toBe(studio.host);
  const guest = await accept(browser, invitation, carl, `https://${studio.host}`);
  await expect(guest).toHaveTitle(new RegExp(studio.name));
  // The host sells him nothing: its terms, and a card for its bills, are not here.
  await expect(guest.getByRole("link", { name: "People" })).toBeVisible();
  await expect(guest.getByRole("link", { name: /^(Bills|What you have)$/ })).toHaveCount(0);
  await guest
    .getByRole("list", { name: /projects/i })
    .getByRole("link")
    .click();
  const about = guest.getByText(/ \(UID \d+\)/);
  await expect(about).toBeVisible();
  const uid = /\(UID (\d+)\)/.exec((await about.textContent()) ?? "")?.[1] ?? "0";
  const theirs = [carl.project, uid] as const;
  carls = theirs;
  const [site = "none"] = carl.domains;
  await openSection(guest, "Domains");
  for (const name of carl.domains) {
    systemCheck("dns-says", ...theirs, `mail.${name}`, "A", "198.18.53.55");
    await addDomain(guest, name);
    systemCheck("dns-answers", ...theirs, name, "NS", ...studio.names.map((n) => `${n}.`));
    systemCheck("dns-lead", ...theirs, name, ...studio.names);
    await guest.getByRole("button", { name: "All domains" }).click();
  }
  await openSection(guest, "Sites");
  const form = guest.getByRole("form", { name: "New site" });
  await form.getByLabel("Site name").fill("coffee");
  await form.getByLabel("Domain", { exact: true }).fill(site);
  await form.getByText("PHP", { exact: true }).click();
  await form.getByRole("button", { name: "Create site" }).click();
  await expect(entry(guest, "Sites", "coffee")).toContainText(site);
  systemCheck("reseller-site", ...theirs, site);

  await throughRosa(guest, seller);
  await manyAtOnce(seller, theirs);

  // Whoever comes to her address finds her name, and nothing that the host sells or ends.
  const visitor = await stranger(browser, `https://${studio.host}`);
  for (const path of ["/", "/store", "/store/help", "/report", "/cancel", "/withdraw"]) {
    await visitor.goto(path);
    await expect(visitor.locator("main")).toBeVisible();
    await visitor.waitForLoadState("networkidle");
    const all = await visitor.content();
    for (const words of [first, host.name]) {
      expect(all, `${path} of ${studio.name}`).not.toContain(words);
    }
    await expect(
      visitor.getByRole("link", { name: /^(Cancel a contract|Withdraw from contract here)$/ }),
    ).toHaveCount(0);
  }
  await visitor.context().close();
  systemCheck("brand-pages", ...theirs, studio.host, studio.name, first, host.name);
  systemCheck(
    ...["brand-emails", ...theirs, carl.email, `${studio.name} <${studio.sender}>`],
    ...[studio.host, first, host.name, "2"],
  );
  systemCheck(
    ...["reseller-attacks", ...theirs, first, studio.host, rosa.email, carl.email],
    sold.project,
  );

  // The host stops Rosa. Carl's website goes on until somebody says otherwise.
  await page.goto("/console/customers");
  await entry(page, "Customers", rosa.name).getByRole("link").first().click();
  await page.getByRole("button", { name: "Stop them…" }).click();
  const stop = page.getByRole("form", { name: `Stop ${rosa.name}` });
  await stop.getByLabel("Why").fill("Nobody answers us.");
  await stop.getByRole("button", { name: `Stop ${rosa.name}` }).click();
  await expect(page.getByRole("button", { name: "Let them go on" })).toBeVisible();
  await seller.goto("/console");
  await expect(seller.getByText("Nobody answers us.")).toBeVisible();
  systemCheck("reseller-held", ...theirs, first, rosa.email);
  systemCheck("reseller-site", ...theirs, site);
  await page.getByRole("button", { name: "Suspend the projects of their customers…" }).click();
  const below = page.getByRole("form", { name: `Suspend the projects below ${rosa.name}` });
  await expect(below).toContainText("This stops 1 site of 1 customer");
  await below.getByLabel("Why").fill("Write to help@ada.example.");
  await below.getByRole("button", { name: "Suspend 1 project" }).click();
  await expect(page.getByRole("button", { name: "Let these projects go on" })).toBeVisible();
  systemCheck("suspended", ...theirs, site, "help@ada.example");
  systemCheck("brand-stopped", ...theirs, site, studio.host, first);
  await page.getByRole("button", { name: "Let these projects go on" }).click();
  await page.getByRole("button", { name: "Let them go on" }).click();
  await expect(page.getByRole("button", { name: "Stop them…" })).toBeVisible();
  systemCheck("reseller-site", ...theirs, site);
});

test("another firm sells beside it, with goods, bills and books of its own", async ({
  browser,
}) => {
  if (!sold) return test.skip(true, "nothing was sold");
  test.setTimeout(20 * 60_000);
  const first = new URL(settings.baseURL).host;
  await brandOfGreen();

  // It is added where the first one says who it is, and Sales is about the new one from then on.
  await page.goto("/console/sales/seller");
  await page.getByRole("button", { name: "Add another firm…" }).click();
  const form = page.getByRole("form", { name: "Another firm" });
  await form.getByLabel("Legal name").fill(green.legal);
  await form.getByLabel("Name that people know").fill(green.name);
  await form.getByLabel("Street and number").fill("1 Market Street");
  await form.getByLabel("City").fill("Dublin");
  await form.getByLabel("Country").selectOption({ label: "Ireland" });
  await form.getByLabel(/^IBAN/).fill(green.iban);
  await form.getByLabel("Currency").selectOption("EUR");
  await form.getByLabel("The brand at which it sells").selectOption({ label: green.name });
  await confirmed(
    page,
    () => form.getByRole("button", { name: "Add this firm" }).click(),
    page.getByLabel("Firm", { exact: true }),
  );
  const shown = page.getByLabel("Firm", { exact: true }).locator("option:checked");
  await expect(shown).toHaveText(green.name);

  // It begins with nothing of the first one, and can call all as that does.
  await page.goto("/console/sales");
  await expect(shown).toHaveText(green.name);
  await expect(page.getByText("No products yet")).toBeVisible();
  const sections = page.getByRole("navigation", { name: "Sections of sales" });
  await expect(sections.getByRole("link", { name: "Domains" })).toHaveCount(0);
  await newProduct([[1, "Each month", "9.90"]]);
  await sayWhoSells(page, { email: green.email, phone: "+353 1 555 0100" });
  await publishTexts(page);
  await page.goto("/console/sales/renewals");
  await page.getByRole("button", { name: "Turn them on" }).click();
  await expect(page.getByText(/^They are on\./)).toBeVisible();
  await openTheShop(page);
  await expect(page.getByRole("link", { name: `https://${green.host}/store` })).toBeVisible();

  // Somebody finds it, and orders by transfer: this firm has no Stripe.
  const buys = await stranger(browser, `https://${green.host}`);
  await buys.goto("/store?language=en");
  await expect(buys.getByRole("main")).toContainText("€9.90");
  await expect(buys.getByRole("main")).not.toContainText("€6.50");
  expect(await buys.content()).not.toContain(host.name);
  await orderByTransfer(buys, { ...ina, product, begins: "Empty", domain: "" });
  await expect(
    buys.getByRole("heading", { name: "Thank you. Now send the money, please" }),
  ).toBeVisible();
  const ordered = await numberOf(buys);
  await expect(buys.getByText(green.iban.replace(/(.{4})(?=.)/g, "$1 "))).toBeVisible();

  // The bill is the first one of this firm, with the number that the first one of the other has.
  await page.goto("/console/sales/bills");
  const bills = page.getByRole("list", { name: "Bills" }).getByRole("listitem");
  await expect(bills).toHaveCount(1);
  await expect(bills).toContainText(ina.name);
  const number = (await bills.getByRole("link").textContent()) ?? "none";
  expect(number).toMatch(/-0001$/);
  const choice = page.getByLabel("Firm", { exact: true });
  await choice.selectOption({ index: 0 });
  await expect(bills.filter({ hasText: number })).toHaveCount(1);
  await expect(bills.filter({ hasText: ina.name })).toHaveCount(0);
  await expect(bills.filter({ hasText: tilda.name }).first()).toBeVisible();

  // The money comes, and is written down with whoever it is for.
  await choice.selectOption({ label: green.name });
  await bills.getByRole("link").click();
  await page.getByRole("link", { name: "The customer" }).click();
  await page.getByRole("button", { name: "Write a payment down…" }).click();
  await page.getByRole("button", { name: "Write it down" }).click();
  await expect(page.getByText("They owe nothing.").first()).toBeVisible();
  await expect(page.getByText(`and buys from ${green.name}.`)).toBeVisible();
  // A transfer takes days, so her page does not look every few seconds.
  await expect(async () => {
    await buys.reload();
    await expect(buys.getByRole("link", { name: "Open your site" })).toBeVisible({
      timeout: 3_000,
    });
  }).toPass({ timeout: 3 * 60_000 });
  systemCheck(
    ...["mail", ...nobody, ina.email, `Your order ${ordered} at ${green.name}`],
    ...[`From: ${green.name} <panel@innkeeper.test>`, "Price: €9.90 a month"],
  );
  for (const path of ["/", "/store", "/withdraw", "/cancel", "/sign-in"]) {
    await buys.goto(path);
    await expect(buys.locator("main")).toBeVisible();
    await buys.waitForLoadState("networkidle");
    for (const words of [first, host.name]) {
      expect(await buys.content(), `${path} of ${green.name}`).not.toContain(words);
    }
  }

  // She cannot go to the other firm as long as she has something.
  const brand = page.getByLabel("Give them another");
  await brand.selectOption({ label: host.name });
  await expect(page.getByText(`They buy from ${host.name} there`)).toBeVisible();
  await confirmed(
    page,
    () => page.getByRole("button", { name: "Give them this brand" }).click(),
    page.getByText(/still has a product\./),
  );
});

test("the reseller sells to her own customers, and the host sees nothing of it", async ({
  browser,
}) => {
  const seller = rosas;
  if (!seller) return test.skip(true, "nobody is a reseller");
  test.setTimeout(20 * 60_000);
  const first = new URL(settings.baseURL).host;

  // The host says that she may.
  await page.goto("/console/resellers");
  await page.getByRole("button", { name: "Change Studio" }).click();
  const may = page.getByRole("form", { name: "Change Studio" });
  await may.getByLabel("They may sell to their customers here").check();
  await may.getByRole("button", { name: "Save plan" }).click();
  await expect(entry(page, "Plans for resellers", "Studio")).toContainText("they may sell here");

  // She begins, and says who she is.
  await seller.goto("/console");
  await seller.getByRole("link", { name: "Sales", exact: true }).click();
  const who = seller.getByRole("form", { name: "Who sells" });
  await confirmed(
    seller,
    () => seller.getByRole("button", { name: `Sell here as ${rosa.name}` }).click(),
    who,
  );
  const sections = seller.getByRole("navigation", { name: "Sections of sales" });
  await expect(sections.getByRole("link", { name: "Domains" })).toHaveCount(0);
  await expect(seller.getByLabel("Firm", { exact: true })).toHaveCount(0);
  await who.getByLabel("Legal name").fill(atelier.legal);
  await who.getByLabel("Street and number").fill("7 Mill Lane");
  await who.getByLabel("City").fill("Dublin");
  await who.getByLabel("Country").selectOption({ label: "Ireland" });
  await who.getByLabel(/^IBAN/).fill(atelier.iban);
  await who.getByLabel("Currency").selectOption("EUR");
  await who.getByLabel("Email").fill(studio.email);
  await who.getByLabel("Phone").fill(atelier.phone);
  await confirmed(
    seller,
    () => who.getByRole("button", { name: "Save who sells" }).click(),
    seller.getByText("Saved.", { exact: true }),
  );
  await sayWhoSells(seller, { email: studio.email, phone: atelier.phone });
  await seller.goto("/console/sales");
  await expect(seller.getByText("No products yet")).toBeVisible();
  await newProduct([[1, "Each month", "15"]], seller, "Coffee house");
  await publishTexts(seller);
  await seller.goto("/console/sales/renewals");
  await seller.getByRole("button", { name: "Turn them on" }).click();
  await expect(seller.getByText(/^They are on\./)).toBeVisible();

  // New sites get addresses of hers, once these lead here.
  await seller.goto("/console/sales/shop");
  await seller.getByRole("button", { name: "Use a domain of yours" }).click();
  const below = seller.getByRole("form", { name: "Domain for new sites" });
  await below.getByLabel("Domain", { exact: true }).fill(atelier.sites);
  await below.getByRole("button", { name: "Save" }).click();
  await expect(seller.getByText(/do not lead here yet/)).toBeVisible();
  systemCheck("dns-says", ...nobody, `*.${atelier.sites}`, "A", settings.publicIPv4);
  await expect(async () => {
    await below.getByRole("button", { name: "Save" }).click();
    await expect(seller.getByText("Leads here", { exact: true })).toBeVisible({ timeout: 5_000 });
  }).toPass({ timeout: 90_000 });
  await openTheShop(seller, undefined, true);

  // Somebody finds her shop, orders, and sends the money to her.
  const buys = await stranger(browser, `https://${studio.host}`);
  await buys.goto("/store?language=en");
  await expect(buys.getByRole("main")).toContainText("€15.00");
  await expect(buys.getByRole("main")).not.toContainText("Reselling");
  await orderByTransfer(buys, { ...nora, product, begins: "Empty", domain: "" });
  await expect(
    buys.getByRole("heading", { name: "Thank you. Now send the money, please" }),
  ).toBeVisible();
  const ordered = await numberOf(buys);
  await expect(buys.getByText(atelier.iban.replace(/(.{4})(?=.)/g, "$1 "))).toBeVisible();
  await seller.goto("/console/sales/bills");
  const bills = seller.getByRole("list", { name: "Bills" }).getByRole("listitem");
  await expect(bills).toHaveCount(1);
  await expect(bills).toContainText(nora.name);
  await bills.getByRole("link").click();
  await seller.getByRole("link", { name: "The customer" }).click();
  await seller.getByRole("button", { name: "Write a payment down…" }).click();
  await seller.getByRole("button", { name: "Write it down" }).click();
  await expect(seller.getByText("They owe nothing.").first()).toBeVisible();
  const open = buys.getByRole("link", { name: "Open your site" });
  await expect(async () => {
    await buys.reload();
    await expect(open).toBeVisible({ timeout: 3_000 });
  }).toPass({ timeout: 3 * 60_000 });
  const site = new URL((await open.getAttribute("href")) ?? "").host;
  expect(site).toMatch(new RegExp(`\\.${atelier.sites}$`));
  systemCheck(
    ...["mail", ...nobody, nora.email, `Your order ${ordered} at ${studio.name}`],
    ...[`From: ${studio.name} <${studio.sender}>`, "Price: €15.00 a month"],
  );
  for (const path of ["/", "/store", "/store/help", "/withdraw", "/cancel", "/sign-in"]) {
    await buys.goto(path);
    await expect(buys.locator("main")).toBeVisible();
    await buys.waitForLoadState("networkidle");
    for (const words of [first, host.name]) {
      expect(await buys.content(), `${path} of ${studio.name}`).not.toContain(words);
    }
  }

  // The host sees who her customer is, and nothing of what was sold.
  await page.goto("/console/sales/bills");
  const choice = page.getByLabel("Firm", { exact: true });
  await expect(choice.getByRole("option")).toHaveText([host.name, green.name]);
  for (const name of [host.name, green.name]) {
    await choice.selectOption({ label: name });
    await expect(page.getByRole("list", { name: "Bills" })).toBeVisible();
    await expect(page.getByRole("list", { name: "Bills" })).not.toContainText(nora.name);
  }
  await page.goto("/console/customers");
  await entry(page, "Customers", nora.name).getByRole("link").first().click();
  await expect(page.getByRole("heading", { name: nora.name })).toBeVisible();
  await expect(page.getByText(/, but not what they sell\.$/)).toBeVisible();
  await expect(page.getByText(/^They owe/)).toHaveCount(0);
  await page.goto("/console/audit");
  await expect(
    page.getByText(`About the sales of ${rosa.name}, which are not yours to see.`).first(),
  ).toBeVisible();
  expect(await page.getByRole("main").textContent()).not.toMatch(/15\.00|1500/);

  // With no room left, her shop has nothing to sell, and nobody pays for what cannot be made.
  const projects = async (most: string) => {
    await page.goto("/console/resellers");
    await page.getByRole("button", { name: "Change Studio" }).click();
    const form = page.getByRole("form", { name: "Change Studio" });
    await form.getByLabel("Projects").fill(most);
    await form.getByRole("button", { name: "Save plan" }).click();
    await expect(form).toHaveCount(0);
  };
  await projects("2");
  await buys.goto("/store?language=en");
  await expect(buys.getByRole("main")).toBeVisible();
  await buys.waitForLoadState("networkidle");
  await expect(buys.getByRole("link", { name: `Order ${product}`, exact: true })).toHaveCount(0);
  await projects("5");
  await buys.reload();
  await expect(buys.getByRole("link", { name: `Order ${product}`, exact: true })).toBeVisible();

  // The host takes Nora over. Her website goes on, and Rosa keeps the bill.
  await page.goto("/console/customers");
  await entry(page, "Customers", nora.name).getByRole("link").first().click();
  const over = page.getByRole("button", { name: `Take ${nora.name} over` });
  await page.getByRole("button", { name: "Take them over…" }).click();
  await confirmed(
    page,
    () => over.click(),
    page.getByText(/they have a contract with their reseller/),
  );
  await page.getByRole("button", { name: "Take them over…" }).click();
  await page.getByLabel(`End what they have from ${rosa.name}`).check();
  await confirmed(page, () => over.click(), page.getByText(`and buys from ${host.name}.`));
  await expect(page.getByText("Nothing yet.")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Bills and payments" })).toBeVisible();
  await expect(page.getByRole("list", { name: "Bills" })).toHaveCount(0);
  systemCheck(
    ...["mail", ...nobody, nora.email, `${host.name} looks after your websites from now on`],
    ...[from, `What you had from ${studio.name} has ended today: ${product} (`],
  );
  systemCheck("reseller-site", ...nobody, site);
  await seller.goto("/console/sales/bills");
  await expect(bills).toHaveCount(1);
  await expect(bills).toContainText(nora.name);
  await seller.goto("/console/customers");
  await expect(entry(seller, "Customers", carl.company)).toBeVisible();
  await expect(seller.getByText(nora.name)).toHaveCount(0);
});

test("programs of the reseller sell and read what is hers, and nothing else", async ({
  browser,
}) => {
  const seller = rosas;
  if (!seller || !carls || !sold) return test.skip(true, "nobody is a reseller");
  test.setTimeout(20 * 60_000);
  const first = new URL(settings.baseURL).host;
  systemCheck(
    ...["reseller-sells", ...carls, first, studio.host],
    ...["ada@example.com", rosa.email, carl.email],
  );

  // One that reads.
  await seller.goto("/console");
  await seller.getByRole("link", { name: "Programs", exact: true }).click();
  const form = seller.getByRole("form", { name: "Make a program" });
  const key = async () => {
    const shown = seller.getByLabel("Key", { exact: true });
    await confirmed(
      seller,
      () => form.getByRole("button", { name: "Make it, with a key" }).click(),
      shown,
    );
    const value = await shown.inputValue();
    expect(value).toMatch(/^ikp_[0-9A-Za-z]{49}$/);
    await seller.getByRole("button", { name: "I have it" }).click();
    return value;
  };
  await seller.getByRole("button", { name: "Make a program…" }).click();
  await form.getByLabel("Name", { exact: true }).fill("Bookkeeping");
  await expect(form.getByRole("group", { name: "Servers" })).toHaveCount(0);
  for (const area of ["Customers", "Projects", "Bills and payments", "What happened"]) {
    const levels = form.getByRole("group", { name: area, exact: true });
    await levels.getByText("See", { exact: true }).click();
  }
  systemCheck("reseller-key", ...carls, await key(), sold.project);

  // One that sells, such as a WHMCS of her own.
  await seller.getByRole("button", { name: "Make a program…" }).click();
  await seller.getByRole("button", { name: "Tick what WHMCS needs" }).click();
  const shop = await key();
  systemCheck("dns-says", ...nobody, shoes.domain, "A", settings.publicIPv4);
  systemCheck("whmcs-start", ...carls, shop, "Coffee house");
  systemCheck("whmcs-order", ...carls, shop, shoes.domain);
  const project = systemCheck("whmcs-name", ...carls, shop).trim();
  await seller.getByRole("button", { name: "What it sells: WHMCS" }).click();
  await expect(
    seller.getByRole("list", { name: "Projects of WHMCS" }).getByRole("listitem"),
  ).toHaveText([/Number 4711 there · John O'Neill/]);
  await seller.goto("/console/customers");
  await expect(entry(seller, "Customers", shoes.name)).toBeVisible();

  // The click there opens the panel at her address, and there is no word of the host.
  const link = new URL(systemCheck("whmcs-click", ...carls, shop).trim());
  expect(link.host).toBe(studio.host);
  const client = await stranger(browser, `https://${studio.host}`);
  await client.goto(`${link.pathname}${link.hash}`);
  await expect(client.getByRole("heading", { name: project, level: 1 })).toBeVisible();
  await expect(client.getByText("You came here from WHMCS")).toBeVisible();
  await client.goto("/panel");
  await expect(client.getByRole("list", { name: "Projects" }).getByRole("link")).toHaveText([
    project,
  ]);
  await client.waitForLoadState("networkidle");
  for (const words of [first, host.name]) expect(await client.content()).not.toContain(words);

  // The host sees that there are such programs, and stops one: whoever came with it is out.
  await page.goto("/console/customers");
  await entry(page, "Customers", rosa.name).getByRole("link").first().click();
  const programs = page.getByRole("list", { name: "Programs for their customers" });
  await expect(programs.getByRole("listitem").filter({ hasText: "Bookkeeping" })).toBeVisible();
  await page.getByRole("button", { name: "Stop it: WHMCS" }).click();
  await expect(page.getByRole("button", { name: "Let it go on: WHMCS" })).toBeVisible();
  await client.reload();
  await expect(client).toHaveURL(/\/sign-in/);
  await client.context().close();
  await seller.goto("/console/programs");
  await expect(seller.getByText("Stopped by the host")).toBeVisible();
  await confirmed(
    page,
    () => page.getByRole("button", { name: "Let it go on: WHMCS" }).click(),
    page.getByRole("button", { name: "Stop it: WHMCS" }),
  );
  systemCheckFor(8, "whmcs-end", ...carls, shop);
  await seller.reload();
  await seller.getByRole("button", { name: "Remove…: WHMCS" }).click();
  await seller.getByRole("button", { name: "Remove WHMCS", exact: true }).click();
  await expect(seller.getByRole("button", { name: "Remove…: WHMCS" })).toHaveCount(0);
  systemCheck("whmcs-over", ...carls, shop);
});

/** The project of an account that moved here from that host before. */
const oldies = "oldies";

test("reads the database of a WHMCS, and says what would become of its clients", async () => {
  if (!sold) return test.skip(true, "nobody bought anything");
  test.setTimeout(5 * 60_000);
  const folder = mkdtempSync(join(tmpdir(), "ik-whmcs-"));
  const make = (...args: string[]) =>
    execFileSync(fileURLToPath(new URL("../../../dist/tools/whmcs", import.meta.url)), args);
  const [bad, good] = [join(folder, "bad.sql.gz"), join(folder, "whmcs.sql.gz")];
  make("hostile", bad);
  const day = new Date().toISOString().slice(0, 10);
  make("host", good, day, "80", sold.project, sold.site, tilda.email);

  // The account that Tilda has with that host has moved here already: nothing was sold with it.
  await page.goto("/console/customers");
  await entry(page, "Customers", tilda.name).getByRole("link").first().click();
  await page.getByLabel("New project").fill(oldies);
  await page.getByRole("button", { name: "Create project" }).click();
  await expect(entry(page, "Projects", oldies)).toBeVisible();

  // The page is about the firm that somebody chose last, and Tilda is a customer of the first one.
  await page.goto("/console/sales/whmcs");
  const firm = page.getByLabel("Firm", { exact: true });
  await firm.selectOption({ index: 0 });
  await expect(firm.locator("option:checked")).toHaveText(host.name);
  await expect(page.getByRole("textbox", { name: "Command" })).toHaveValue(
    /^mysqldump .* tblclients /,
  );
  // The row has more sections than there is room for, and the open one is in sight.
  const open = page.locator('nav[aria-label="Sections of sales"] [aria-current="page"]');
  await expect(open).toHaveText("From WHMCS");
  await expect(open).toBeInViewport();
  const dump = page.getByLabel("Dump of the database");
  const read = (file: string, then: Locator) =>
    confirmed(page, () => dump.setInputFiles(file), then);

  // Every client could write into that database. The panel is there all the time.
  await read(bad, page.getByText(/^The database is larger than Innkeeper reads/));

  await read(good, page.getByText(/^Innkeeper understands how your WHMCS reckons/));
  await expect(page.getByText(/^The database is larger/)).toHaveCount(0);
  await expectAccessible(page, "what would become of the clients of a WHMCS");
  const tests = page.getByRole("list", { name: "Tests" });
  await expect(
    tests.getByText(/^(\d+) of \1 bills of the last twelve months come out/),
  ).toBeVisible();
  const money = page.getByRole("region", { name: "In EUR" });
  await expect(money.getByText("A year with WHMCS")).toBeVisible();
  await expect(money.getByText("A year with Innkeeper")).toBeVisible();

  // A product gets a plan, once for all who have it.
  const small = page.getByRole("combobox", { name: /^What Small \w+ becomes$/ });
  await small.selectOption({ label: "Small" });
  await expect(page.getByText("It becomes a new product with the plan Small.")).toBeVisible();

  // Tilda is a customer here already, by her email address.
  await page.getByRole("searchbox", { name: "Find" }).fill(tilda.email);
  const her = page.getByRole("list", { name: "Clients", exact: true }).getByRole("listitem");
  await expect(her).toHaveCount(1);
  await expect(
    her.getByText(/^They are .*, who is here\. Their owner has the same email/),
  ).toBeVisible();
  await her.getByRole("button", { name: /^(Open|Decide \d+): / }).click();
  // It is not the project that she has bought here, though that has the same name. So the host says which one it is.
  const service = page.getByRole("listitem").filter({ hasText: sold.site }).last();
  await expect(service.getByText(/^Its account is not here yet/)).toBeVisible();
  const which = service.getByLabel(/^Project of /);
  await expect(which.getByRole("option", { name: sold.project })).toHaveCount(0);
  await which.selectOption({ label: oldies });
  await service.getByRole("button", { name: "It is this one" }).click();
  await expect(service.getByText(`It goes with the project ${oldies}.`)).toBeVisible();
  await expectAccessible(page, "one client of a WHMCS");

  // WHMCS itself is asked what its clients owe and have. With a wrong secret, it says no.
  systemCheck("old-serve", sold.project, sold.uid, day, "80", sold.site, tilda.email);
  await page.getByText("Ask it…", { exact: true }).click();
  const form = page.getByRole("form", { name: "Ask WHMCS" });
  await form.getByLabel("Address of WHMCS").fill("https://billing.iktest:9444/clientarea.php");
  await form.getByLabel("Identifier").fill("asks");
  await form.getByLabel("Secret").fill("guess");
  await form.getByLabel("It may be a machine in a private network").check();
  const ask = form.getByRole("button", { name: "Ask for each client" });
  await confirmed(page, () => ask.click(), page.getByText("WHMCS says: Authentication Failed."));
  await page.getByRole("button", { name: "Ask again…" }).click();
  await form.getByLabel("Identifier").fill("asks");
  await form.getByLabel("Secret").fill("only-for-clients");
  await confirmed(
    page,
    () => ask.click(),
    page.getByText("80 of 80 clients owe and have what WHMCS says"),
  );
  await expectAccessible(page, "what WHMCS says itself");

  const saved = page.waitForEvent("download");
  await page.getByRole("button", { name: "Save the list of clients" }).click();
  const list = await readFile(await (await saved).path(), "utf8");
  expect(list.split("\n").filter(Boolean)).toHaveLength(81);
  oldDump = good;
});

/** The dump of that WHMCS, once it was read. */
let oldDump = "";

test("the clients of that WHMCS come here, one of them first", async ({ browser }) => {
  if (!sold || !oldDump) return test.skip(true, "no WHMCS was read");
  test.setTimeout(8 * 60_000);
  await page.goto("/console/sales/whmcs");
  // Each product has to have its place, before anybody comes.
  for (const [name, to] of [
    ["Large", "Medium"],
    ["Reseller", "Studio"],
    ["Care", "A new product, something else than hosting"],
  ] as const) {
    await page
      .getByRole("combobox", { name: new RegExp(`^What ${name} \\w+ becomes$`) })
      .selectOption({ label: to });
  }
  await expect(page.getByText(/^It becomes a new product with the plan Medium/)).toBeVisible();
  await page.getByText("The move", { exact: true }).click();
  const needs = card(page, "Before anybody comes").getByRole("listitem");
  const isDone = (n: number) =>
    expect(needs.nth(n).getByText("Done", { exact: true })).toBeVisible();
  for (const n of [0, 1, 2, 3]) await isDone(n);
  await expectAccessible(page, "what comes before the move from a WHMCS");

  // WHMCS is stopped, and only then the last dump is taken.
  await page.getByLabel(/^The job with cron\.php/).check();
  await page.getByLabel(/^WHMCS is in maintenance mode/).check();
  const stopped = page.getByRole("button", { name: "WHMCS is stopped" });
  await confirmed(page, () => stopped.click(), page.getByText(/^On .*, says Ada Example\./));
  await expect(needs.nth(5)).toContainText("Send the database once more");
  await confirmed(
    page,
    () => page.getByLabel("Dump of the database").setInputFiles(oldDump),
    page.getByText(/^It came on /),
  );

  // First Tilda, who is here already.
  const who = card(page, "Who comes");
  const choices = who.getByRole("group", { name: "Clients who can come" }).getByRole("checkbox");
  const here = page.getByRole("list", { name: "Who is here" }).getByRole("listitem");
  const bring = async (count: number) => {
    await who.getByRole("button", { name: "Bring this client…" }).click();
    const go = page.getByRole("button", { name: "Bring them", exact: true });
    await confirmed(
      page,
      () => go.click(),
      here.getByText(/^(On the way|Is here)$/).nth(count - 1),
    );
    await expect(here.getByText("Is here")).toHaveCount(count, { timeout: 60_000 });
  };
  const tildas = async () => {
    await who.getByLabel("Find a client who can come").fill(tilda.email);
    await expect(choices).toHaveCount(1);
    await choices.check();
  };
  await tildas();
  await bring(1);
  await expectAccessible(page, "the move from a WHMCS");

  // She has what she had there: the contract, what is open, and her bills to read.
  await here.first().getByRole("link").click();
  await expect(page.getByRole("heading", { name: tilda.name, level: 1 })).toBeVisible();
  const old = card(page, "Bills from before");
  await old
    .getByRole("button", { name: /^Bill / })
    .first()
    .click();
  await expect(
    page.getByRole("dialog").getByText(/^This is what the bill said|Written by/),
  ).toBeVisible();
  await expectAccessible(page, "a bill from before");

  // She can go back, as long as nothing has happened here. Then she comes again.
  await page.goto("/console/sales/whmcs");
  await here.getByRole("button", { name: /^Take back: / }).click();
  const back = page.getByRole("button", { name: "Take them back" });
  await confirmed(page, () => back.click(), here.getByText("Went back"));
  await tildas();
  await bring(1);

  // Then somebody whom nobody knows here yet.
  await expect(choices.first()).toBeVisible();
  const stranger = who
    .getByRole("group")
    .getByText(/^Client \d+, \S+@/)
    .first();
  const [, number = "0", email = "none"] =
    /^Client (\d+), (\S+)/.exec((await stranger.textContent()) ?? "") ?? [];
  await choices.first().check();
  await bring(2);

  // The stranger has saved a card with WHMCS, which is at Stripe. She has saved none there.
  systemCheck("old-card", sold.project, sold.uid, number);
  const cards = card(page, "Their cards");
  await cards.getByText("Ask it…", { exact: true }).click();
  const form = cards.getByRole("form", { name: "Ask WHMCS for cards" });
  await form.getByLabel("Address of WHMCS").fill("https://billing.iktest:9444");
  await form.getByLabel("Identifier").fill("asks");
  await form.getByLabel("Secret").fill("only-for-clients");
  await form.getByLabel("It may be a machine in a private network").check();
  await confirmed(
    page,
    () => form.getByRole("button", { name: "Ask for their cards" }).click(),
    cards.getByText("1 pays with their card here."),
  );
  await expect(cards.getByText("1 has saved no card.")).toBeVisible();
  await expectAccessible(page, "the cards of a WHMCS");

  // Both are written to, slowly. She signs in as always, and the stranger is invited.
  const letters = card(page, "The letter");
  await letters.getByLabel("What you want to say besides").fill("We are closed on Monday.");
  await letters.getByRole("button", { name: "Read one first…" }).click();
  const letter = page.getByRole("dialog");
  await expect(letter.getByText("We are closed on Monday.")).toBeVisible();
  await expectAccessible(page, "a letter to whoever came from a WHMCS");
  await letter.getByRole("button", { name: "Close" }).first().click();
  const write = letters.getByRole("button", { name: "Write to 2 customers" });
  await confirmed(page, () => write.click(), letters.getByText(/letters? goe?s? out|with one\./));
  await expect(letters.getByText("2 customers with one.")).toBeVisible({ timeout: 60_000 });
  systemCheck("mail-line", ...nobody, email, "ending in 4242", "came along");
  const invited = await accept(browser, invitationOf(email), { name: "Stranger", email });
  // The addresses of WHMCS lead to what is here now.
  await invited.goto("/clientarea.php?action=invoices");
  await expect(invited).toHaveURL(/\/panel\/bills$/);
  await expect(invited.getByText(/Visa card ending in 4242/)).toBeVisible();
  const before = card(invited, "Bills from before").getByRole("button", { name: /^Bill / });
  const bill = (await before.first().textContent()) ?? "";
  // The address has the number that WHMCS itself has for it, which test/whmcs begins with 1000. Once a bill is paid, another one stands on it.
  const own = Number(/\d+$/.exec(bill)?.[0]);
  await invited.goto(`/billing/viewinvoice.php?id=${bill.includes("-") ? own + 999 : own}`);
  await expect(invited.getByRole("dialog", { name: bill })).toBeVisible();
  await invited.context().close();
  await page.reload();
  await expect(here.getByText(/They have a passkey here\./)).toHaveCount(2);

  // What was read can go now. Who is here stays written down.
  systemCheck("old-forgotten", sold.project, sold.uid);
  await page.getByRole("button", { name: "Delete all of it…" }).click();
  await page.getByRole("button", { name: "Delete it", exact: true }).click();
  await expect(who).toHaveCount(0);
  await expect(here).toHaveCount(2);
});

/** The link in the invitation that somebody got by email. */
const invitationOf = (email: string) =>
  /https:\S+\/invite#token=[\w-]+/.exec(
    systemCheck("mail-line", ...nobody, email, "://", "/invite#"),
  )?.[0] ?? "none";

/** The host makes a plan for resellers, and sells it. */
async function sellReselling() {
  await page.goto("/console/resellers");
  const plan = page.getByRole("form", { name: "New plan for resellers" });
  await plan.getByLabel("Name", { exact: true }).fill("Studio");
  await plan.getByLabel("Customers").fill("5");
  await plan.getByLabel("Projects").fill("5");
  await plan.getByLabel("Disk space (GiB)").fill("50");
  await plan.getByLabel("The largest project that they can make").selectOption({ label: "Small" });
  await plan.getByLabel("They may have a name of their own").check();
  await plan.getByRole("button", { name: "Create plan" }).click();
  await expect(entry(page, "Plans for resellers", "Studio")).toBeVisible();

  await page.goto("/console/sales");
  const form = page.getByRole("form", { name: "New product" });
  await form.getByRole("radio", { name: "Being a reseller" }).check();
  await form.getByLabel("Name", { exact: true }).fill("Reselling");
  await form.getByLabel("Plan for resellers").selectOption({ label: "Studio" });
  await form.getByRole("button", { name: "Add a price" }).click();
  const price = form.getByRole("group", { name: "Price 1" });
  await price.getByLabel("Currency").selectOption("EUR");
  await price.getByLabel("Paid").selectOption({ label: "Each month" });
  await price.getByLabel("Amount").fill("25");
  await form.getByRole("radio", { name: "On sale" }).check();
  await form.getByRole("button", { name: "Add product" }).click();
  await expect(entry(page, "Products", "Reselling")).toBeVisible();
}

/** A reseller takes a name of their own, with a look, a sender, and names for the name servers. */
async function ownName(seller: Page) {
  await seller.goto("/console/brands");
  const names = seller.getByRole("form", { name: "A name of your own" });
  await names.getByLabel("Name", { exact: true }).fill(studio.name);
  await names.getByLabel("Address of its panel").fill(studio.host);
  await names.getByLabel("Where its customers write to").fill(studio.email);
  const add = names.getByRole("button", { name: "Add it" });
  // Nobody takes an address that leads somewhere else: it could be somebody's.
  await confirmed(seller, () => add.click(), names.getByRole("alert"));
  for (const name of [studio.host, ...studio.names]) {
    systemCheck("dns-says", ...nobody, name, "A", settings.publicIPv4);
  }
  await expect(async () => {
    await add.click();
    await expect(seller.getByText("Leads here", { exact: true })).toBeVisible({ timeout: 5_000 });
  }).toPass({ timeout: 90_000 });

  await seller.getByRole("button", { name: `Change the look of ${studio.name}` }).click();
  const look = seller.getByRole("form", { name: `Colour of ${studio.name}` });
  await look.getByLabel("Colour", { exact: true }).fill(studio.colour);
  await look.getByRole("button", { name: "Save the colour" }).click();
  await expect(look).toHaveCount(0);
  await seller.getByRole("button", { name: `Change the emails of ${studio.name}` }).click();
  const emails = seller.getByRole("form", { name: `Emails of ${studio.name}` });
  await emails.getByLabel("Its emails are from").fill(studio.sender);
  await confirmed(
    seller,
    () => emails.getByRole("button", { name: "Save" }).click(),
    seller.getByText(new RegExp(`Its emails come from ${studio.sender}`)),
  );
  await emails.getByRole("button", { name: "Close" }).click();
  await seller.getByRole("button", { name: `Change the name servers of ${studio.name}` }).click();
  const servers = seller.getByRole("form", { name: `Name servers of ${studio.name}` });
  await servers.getByLabel("Names of the name servers").fill(studio.names.join("\n"));
  await servers.getByRole("button", { name: "Look where they lead" }).click();
  await servers.getByRole("button", { name: "Use them" }).click();
  await expect(
    seller.getByText(`Its name servers are ${studio.names.join(" and ")}.`),
  ).toBeVisible();
}

/** Adds a domain to the project whose section Domains is open, and waits until it is there. */
async function addDomain(on: Page, domain: string) {
  await on.getByRole("button", { name: "Add a domain" }).click();
  await on.getByLabel("Domain", { exact: true }).fill(domain);
  await on.getByRole("button", { name: "Look for its records" }).click();
  const found = on.getByRole("region", { name: `Records of ${domain}` });
  await found.getByRole("button", { name: new RegExp(`^Add ${domain}`) }).click();
  const state = on.getByRole("heading", { name: domain, exact: true }).locator("..");
  await expect(state.getByText("Ready", { exact: true })).toBeVisible({ timeout: 4 * 60_000 });
}

/** Carl asks Rosa, she asks the host, and he hears only of her. */
async function throughRosa(guest: Page, seller: Page) {
  const subject = "Mail to my cousin";
  await guest.goto("/panel/help");
  await guest.getByRole("button", { name: "Ask for help" }).click();
  await guest.getByLabel("In a few words").fill(subject);
  await guest.getByLabel("What happened").fill("It comes back.");
  await guest.getByRole("button", { name: "Send", exact: true }).click();
  await expect(guest.getByRole("heading", { name: subject })).toBeVisible();
  const asked = guest.url();
  await seller.goto("/console/support");
  await seller.getByRole("link", { name: subject }).click();
  await seller.getByRole("button", { name: "Pass it on…" }).click();
  const on = seller.getByRole("form", { name: "Ask your host" });
  await expect(on.getByLabel("What your host is to know")).toHaveValue(/It comes back\./);
  await on.getByLabel("Subject").fill("Does port 25 work?");
  await on.getByRole("button", { name: "Ask your host" }).click();
  const passed = seller.getByRole("list", { name: "Asked of your host" }).getByRole("link");
  await expect(passed).toBeVisible();
  const here = seller.url();

  await page.goto("/console/support");
  await expect(page.getByRole("link", { name: subject })).toHaveCount(0);
  await page.getByRole("link", { name: "Does port 25 work?" }).click();
  await page.getByLabel(/^To /).fill("It does. Their server is full.");
  await page.getByRole("button", { name: "Send, and close it" }).click();
  await expect(page.getByText("It does. Their server is full.")).toBeVisible();

  await passed.click();
  await expect(seller.getByText("It does. Their server is full.")).toBeVisible();
  await seller.goto(here);
  await seller.getByLabel(/^To /).fill("Your cousin’s mailbox is full.");
  await seller.getByRole("button", { name: "Send, and close it" }).click();
  await guest.goto(asked);
  await expect(guest.getByText("Your cousin’s mailbox is full.")).toBeVisible();
  await expect(guest.getByText("Their server is full.")).toHaveCount(0);
  await expect(guest.getByText(host.name)).toHaveCount(0);
}

/** One change in all domains of a reseller's customers, seen before, and taken back. */
async function manyAtOnce(seller: Page, theirs: readonly [string, string]) {
  const says = (...data: string[]) => {
    for (const name of carl.domains) systemCheck("dns-answers", ...theirs, name, "MX", ...data);
  };
  await seller.goto("/console/domains");
  await seller.getByLabel("Choose all that are shown").check();
  await seller.getByRole("radio", { name: "Set a record" }).check();
  await seller.getByLabel("Type").selectOption("MX");
  await seller.getByLabel("Mail server").fill("mx.studio.iktest");
  await seller.getByLabel("Priority").fill("5");
  await seller.getByRole("button", { name: "See what changes in 2 domains" }).click();
  const changes = seller.getByRole("list", { name: "What changes" });
  for (const name of carl.domains) await expect(changes).toContainText(name);
  await expect(changes).toContainText("mx.studio.iktest");
  await seller.getByRole("button", { name: "Change 2 domains" }).click();
  await expect(seller.getByText(/^2 domains are changed\./)).toBeVisible();
  says("5 mx.studio.iktest.");
  await seller.getByRole("button", { name: "Take it back" }).click();
  await expect(seller.getByText("All is as before in 2 domains.")).toBeVisible();
  says("none");
}

/** Has Innkeeper look at once for what is due, and not within the hour: it does when this is saved. */
async function innkeeperLooks() {
  await page.goto("/console/sales/renewals");
  const form = page.getByRole("form", { name: "Bills that come by themselves" });
  const saved = page.waitForResponse(/\/SetAutomaticBilling$/);
  await form.getByRole("button", { name: "Save" }).click();
  expect((await saved).ok()).toBe(true);
}

/** What a page of numbers says of something. */
const fact = (name: string) =>
  page
    .locator("dl > div")
    .filter({ has: page.getByText(name, { exact: true }) })
    .locator("dd");

/** Gives the host a second brand, with a look, a sender, names for the name servers, and a shop. */
async function addBrand() {
  // The host's own name servers, whose names the brand's are beside.
  await page.goto("/console/settings");
  await page.getByRole("button", { name: "Change Server identity" }).click();
  await page.getByRole("radio", { name: "This installation" }).check();
  await page
    .getByRole("textbox", { name: "Name servers" })
    .fill("ns1.host.iktest, ns2.host.iktest");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Saved.")).toBeVisible();

  // Its status page is one for all, and has the name of whose address it is at.
  await page.goto("/console/answers/status");
  await page.getByRole("button", { name: "Show a status page" }).click();
  await expect(page.getByRole("button", { name: "Something is wrong…" })).toBeVisible();

  await page.goto("/console/brands");
  await page.getByRole("button", { name: "Add a brand" }).click();
  const names = page.getByRole("form", { name: "Another brand" });
  await names.getByLabel("Name", { exact: true }).fill(blue.name);
  await names.getByLabel("Address of its panel").fill(blue.host);
  await names.getByLabel("Where its customers write to").fill(blue.email);
  await names.getByRole("button", { name: "Add it" }).click();
  const card = page
    .getByRole("list", { name: "Brands" })
    .getByRole("listitem")
    .filter({
      has: page.getByRole("heading", { name: blue.name }),
    });
  await expect(card.getByRole("list", { name: "Records to enter" })).toContainText(
    settings.publicIPv4,
  );
  for (const name of [blue.host, ...blue.names]) {
    systemCheck("dns-says", ...nobody, name, "A", settings.publicIPv4);
  }
  await expect(async () => {
    await card.getByRole("button", { name: "Look again" }).click();
    await expect(card.getByText("Leads here", { exact: true })).toBeVisible({ timeout: 3_000 });
  }).toPass({ timeout: 90_000 });

  await card.getByRole("button", { name: `Change the look of ${blue.name}` }).click();
  const look = card.getByRole("form", { name: `Colour of ${blue.name}` });
  await look.getByLabel("Colour", { exact: true }).fill(blue.colour);
  for (const label of ["Logo", "Icon"]) {
    const given = page.waitForResponse(/\/SetPicture$/);
    await card.getByLabel(label, { exact: true }).setInputFiles({
      name: "picture.png",
      mimeType: "image/png",
      buffer: await picture(label === "Logo" ? 220 : 96, label === "Logo" ? 72 : 96),
    });
    expect((await given).ok()).toBe(true);
  }
  await look.getByRole("button", { name: "Save the colour" }).click();
  await expect(look).toHaveCount(0);

  await card.getByRole("button", { name: `Change the emails of ${blue.name}` }).click();
  const emails = card.getByRole("form", { name: `Emails of ${blue.name}` });
  await emails.getByLabel("Its emails are from").fill(blue.sender);
  await confirmed(
    page,
    () => emails.getByRole("button", { name: "Save" }).click(),
    card.getByText(`Its emails come from ${blue.sender}, through your relay.`),
  );
  await emails.getByRole("button", { name: "Send a test" }).click();
  await expect(emails.getByText("The relay took an email to ada@example.com.")).toBeVisible();
  await emails.getByRole("button", { name: "Close" }).click();

  await card.getByRole("button", { name: `Change the name servers of ${blue.name}` }).click();
  const servers = card.getByRole("form", { name: `Name servers of ${blue.name}` });
  await servers.getByLabel("Names of the name servers").fill(blue.names.join("\n"));
  await servers.getByRole("button", { name: "Look where they lead" }).click();
  await servers.getByRole("button", { name: "Use them" }).click();
  await expect(card.getByText(`Its name servers are ${blue.names.join(" and ")}.`)).toBeVisible();

  await card.getByRole("button", { name: `Open the shop of ${blue.name}` }).click();
  await expect(card.getByText("Its shop is open while yours is.")).toBeVisible();
}

/** A third brand, for another firm: a name and an address, and nothing more. */
async function brandOfGreen() {
  await page.goto("/console/brands");
  await page.getByRole("button", { name: "Add a brand" }).click();
  const names = page.getByRole("form", { name: "Another brand" });
  await names.getByLabel("Name", { exact: true }).fill(green.name);
  await names.getByLabel("Address of its panel").fill(green.host);
  await names.getByLabel("Where its customers write to").fill(green.email);
  await names.getByRole("button", { name: "Add it" }).click();
  const card = page
    .getByRole("list", { name: "Brands" })
    .getByRole("listitem")
    .filter({ has: page.getByRole("heading", { name: green.name }) });
  systemCheck("dns-says", ...nobody, green.host, "A", settings.publicIPv4);
  await expect(async () => {
    await card.getByRole("button", { name: "Look again" }).click();
    await expect(card.getByText("Leads here", { exact: true })).toBeVisible({ timeout: 3_000 });
  }).toPass({ timeout: 90_000 });
}

/** Words in the uploaded files that no visitor may get. */
const planted = "drawn-at-home-by-Ada";
/** A picture as a browser makes it, with words of ours behind it. */
async function picture(width: number, height: number): Promise<Buffer> {
  const url = await page.evaluate(
    ([w, h]) => {
      const canvas = document.createElement("canvas");
      canvas.width = w;
      canvas.height = h;
      const pen = canvas.getContext("2d");
      if (!pen) throw new Error("no canvas");
      pen.fillStyle = "#1A5FB4";
      pen.fillRect(0, 0, w, h);
      pen.fillStyle = "#FFFFFF";
      pen.fillRect(w / 4, h / 4, w / 2, h / 2);
      return canvas.toDataURL("image/png");
    },
    [width, height] as [number, number],
  );
  return Buffer.concat([Buffer.from(url.split(",")[1] ?? "", "base64"), Buffer.from(planted)]);
}

/** Step 2: new sites get a name below a domain of the host's, whose DNS is at another provider. */
async function addressesForNewSites() {
  await page.goto("/console/settings");
  await page.getByRole("button", { name: "Use a domain of yours" }).click();
  const form = page.getByRole("form", { name: "Domain for new sites" });
  await form.getByLabel("Domain", { exact: true }).fill(sites);
  await form.getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("list", { name: "Records to enter" })).toContainText(
    settings.publicIPv4,
  );
  systemCheck("dns-says", ...nobody, `*.${sites}`, "A", settings.publicIPv4);
  await expect(async () => {
    await page.getByRole("button", { name: "Look again" }).click();
    await expect(page.getByText("Leads here", { exact: true })).toBeVisible({ timeout: 3_000 });
  }).toPass({ timeout: 90_000 });
}

/** Step 3. */
async function planAndProduct() {
  await page.goto("/console/plans");
  await page.getByRole("button", { name: "Start with Small, Medium, Large" }).click();
  await expect(page.getByRole("list", { name: "Plans" }).getByRole("listitem")).toHaveCount(3);
  await page.goto("/console/sales");
  await newProduct([
    [1, "Each month", "6.50"],
    [2, "Each year", "65"],
  ]);
}

/** Puts hosting on sale, at these prices. */
async function newProduct(prices: [number, string, string][], on = page, plan = "Small") {
  const form = on.getByRole("form", { name: "New product" });
  await form.getByLabel("Name", { exact: true }).fill(product);
  await form.getByLabel("Plan").selectOption({ label: plan });
  for (const [n, paid, amount] of prices) {
    await form.getByRole("button", { name: "Add a price" }).click();
    const price = form.getByRole("group", { name: `Price ${n}` });
    await price.getByLabel("Currency").selectOption("EUR");
    await price.getByLabel("Paid").selectOption({ label: paid });
    await price.getByLabel("Amount").fill(amount);
  }
  await form.getByRole("radio", { name: "On sale" }).check();
  await form.getByRole("button", { name: "Add product" }).click();
  await expect(
    on.getByRole("list", { name: "Products", exact: true }).getByText(product, { exact: true }),
  ).toBeVisible();
}

/** Step 6. */
async function waysToBePaid() {
  await page.goto("/console/sales/ways-to-pay");
  await page.getByRole("button", { name: "Connect Stripe…" }).click();
  const keys = page.getByRole("form", { name: "Connect Stripe" });
  await keys.getByLabel("Publishable key").fill("pk_live_madeupmadeupmadeup1");
  await keys.getByLabel("Restricted key").fill("rk_live_madeupmadeupmadeup1");
  await confirmed(
    page,
    () => keys.getByRole("button", { name: "Connect", exact: true }).click(),
    page.getByText("Ada Hosting (acct_1MadeUpHost0001)"),
  );
  for (const section of ["renewals", "not-paid"]) {
    await page.goto(`/console/sales/${section}`);
    await page.getByRole("button", { name: "Turn them on" }).click();
    await expect(page.getByText(/^They are on\./)).toBeVisible();
  }
}

/** Anybody can open the website, without a warning of the browser. */
async function looksAtTheSite(browser: Browser, name: string) {
  const context = await browser.newContext();
  const visitor = await context.newPage();
  await visitor.goto(`https://${name}/`);
  await expect(visitor.locator('meta[name="generator"][content^="WordPress"]')).toHaveCount(1);
  await context.close();
}

/** The customer asks for help in the panel, the host answers, and it helped. */
async function asksAndHearsBack(subject = "The name of my website") {
  const answer = "In WordPress, under Settings, General.";
  await buyer.goto("/panel/help");
  await buyer.getByRole("button", { name: "Ask for help" }).click();
  await buyer.getByLabel("In a few words").fill(subject);
  await buyer.getByLabel("What happened").fill("Where can I change it?");
  await buyer.getByRole("button", { name: "Send", exact: true }).click();
  await expect(buyer.getByRole("heading", { name: subject })).toBeVisible();
  const ticket = buyer.url();
  await page.goto("/console/support");
  await page.getByRole("link", { name: subject }).click();
  await page.getByLabel(/^To /).fill(answer);
  await page.getByRole("button", { name: "Send, and close it" }).click();
  await expect(page.getByText(answer)).toBeVisible();
  await buyer.goto(ticket);
  await expect(buyer.getByText(answer)).toBeVisible();
  const helped = buyer.getByRole("form", { name: "Did that help?" });
  await helped.getByText("Yes", { exact: true }).click();
  await helped.getByRole("button", { name: "Say so" }).click();
  await expect(buyer.getByText("Thank you for saying whether it helped.")).toBeVisible();
}
