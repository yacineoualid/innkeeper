// SPDX-License-Identifier: AGPL-3.0-only

import { appendFileSync } from "node:fs";
import { type Browser, expect, type Page, test } from "@playwright/test";
import { confirmed, firstAdministrator, wizard } from "../lib/newcomer.ts";
import { entry, openSection } from "../lib/panel.ts";
import { addVirtualAuthenticator } from "../lib/passkey.ts";
import { settings } from "../lib/settings.ts";
import { enterCard, openTheShop, order, publishTexts, sayWhoSells, stranger } from "../lib/shop.ts";
import { canCheckSystem, systemCheck } from "../lib/system.ts";

// The exit check of P3 (docs/p3-plan.md, ADR-0058): a new server sells hosting to a stranger, as the
// guide has it (docs/admin/first-sale.md). Then it goes on as a host's month does: the customer asks
// something, their next bill comes and is not paid, the project is suspended, they pay, and it goes
// on. The numbers have to say all of that. It needs a new server of its own, and its setup link.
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
  const form = page.getByRole("form", { name: "New product" });
  await form.getByLabel("Name", { exact: true }).fill(product);
  await form.getByLabel("Plan").selectOption({ label: "Small" });
  for (const [n, paid, amount] of [
    [1, "Each month", "6.50"],
    [2, "Each year", "65"],
  ] as const) {
    await form.getByRole("button", { name: "Add a price" }).click();
    const price = form.getByRole("group", { name: `Price ${n}` });
    await price.getByLabel("Currency").selectOption("EUR");
    await price.getByLabel("Paid").selectOption({ label: paid });
    await price.getByLabel("Amount").fill(amount);
  }
  await form.getByRole("radio", { name: "On sale" }).check();
  await form.getByRole("button", { name: "Add product" }).click();
  await expect(
    page.getByRole("list", { name: "Products", exact: true }).getByText(product, { exact: true }),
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
async function asksAndHearsBack() {
  const subject = "The name of my website";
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
