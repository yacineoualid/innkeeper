// SPDX-License-Identifier: AGPL-3.0-only

import { execSync } from "node:child_process";
import { appendFileSync } from "node:fs";
import { expect, type Page, test } from "@playwright/test";
import { accept, confirmed, firstAdministrator, wizard } from "../lib/newcomer.ts";
import { card, openSection } from "../lib/panel.ts";
import { addVirtualAuthenticator } from "../lib/passkey.ts";
import { settings } from "../lib/settings.ts";
import { canCheckSystem, systemCheck, systemCheckFor } from "../lib/system.ts";

// The exit check of P2 (docs/p2-plan.md, ADR-0043): a new server gets its first customer,
// who has a site and mail on a domain of their own, as the guide has it
// (docs/admin/first-customer.md). Then it gets two hundred projects, some of which behave
// badly, and the pages of the others stay fast. It needs a new server of its own, and its
// setup link.

const customer = { name: "Annas Bakery", project: "bakery", domain: "moved.iktest", site: "web" };
const anna = { name: "Anna Example", email: "anna@bakery.example" };

const count = settings.crowd;
const bad = Math.max(5, Math.round(count / 10));

/** test/server/crowd.sh on the server. */
function crowd(...args: (string | number)[]) {
  execSync([settings.crowdCheck, ...args].join(" "), { stdio: "inherit", timeout: 25 * 60_000 });
}

/** Calls the API as the panel does, in its session. */
async function call<T>(page: Page, method: string, request: unknown): Promise<T> {
  return page.evaluate(
    async ([m, body]) => {
      const res = await fetch(`/rpc/innkeeper.${m}`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: body ?? "{}",
      });
      if (!res.ok) throw new Error(`${m}: ${res.status} ${await res.text()}`);
      return res.json();
    },
    [method, JSON.stringify(request)] as const,
  ) as Promise<T>;
}

/** How many of the things are in each state. */
function states(list: { state?: string }[]): Record<string, number> {
  const out: Record<string, number> = {};
  for (const x of list) out[x.state ?? "?"] = (out[x.state ?? "?"] ?? 0) + 1;
  return out;
}

/** The time that each part took. */
const parts: { name: string; seconds: number }[] = [];
let begun = 0;
function done(name: string) {
  parts.push({ name, seconds: (Date.now() - begun) / 1000 });
  begun = Date.now();
}
const clock = (seconds: number) => `${Math.floor(seconds / 60)} min ${Math.round(seconds % 60)} s`;

test.describe.configure({ mode: "serial" });

/** The host's browser: it stays signed in. */
let page: Page;
test.beforeAll(async ({ browser }) => {
  page = await (await browser.newContext()).newPage();
});

test("a new server has a customer, with a site and mail on their domain", async ({ browser }) => {
  test.skip(
    settings.setupURL === "" || !canCheckSystem,
    "IK_SETUP_URL or IK_SYSTEM_CHECK is not set",
  );
  test.setTimeout(45 * 60_000);
  begun = Date.now();
  await addVirtualAuthenticator(page);
  await firstAdministrator(page);
  await wizard(page, {
    model: "Shared hosting",
    hostName: "host1.example.com",
    nameServers: "ns1.host.iktest, ns2.host.iktest",
  });
  done("The wizard, with name servers of its own");

  // The host: plans, and a customer with a place for a project.
  await page.goto("/console/plans");
  await page.getByRole("button", { name: "Start with Small, Medium, Large" }).click();
  await expect(page.getByRole("list", { name: "Plans" }).getByRole("listitem")).toHaveCount(3);
  await page.goto("/console/customers");
  await page.getByLabel("Name", { exact: true }).fill(customer.name);
  await page.getByLabel("Owner's email address").fill(anna.email);
  const link = page.getByLabel("Invitation link");
  await confirmed(page, () => page.getByRole("button", { name: "Add customer" }).click(), link);
  const invitation = await link.inputValue();
  await page.getByRole("link", { name: customer.name, exact: true }).click();
  const places = page.getByRole("form", { name: "Places for projects" });
  await places.getByLabel("Small").fill("1");
  const saved = page.waitForResponse((r) => r.url().endsWith("/SetPlaces"));
  await places.getByRole("button", { name: "Save places" }).click();
  expect((await saved).status()).toBe(200);
  done("Plans, and a customer with a place for a project");

  // From here on it is the customer, in their own browser.
  const own = await accept(browser, invitation, anna);
  await own.getByLabel("Name", { exact: true }).fill(customer.project);
  await own.getByRole("button", { name: "Create project" }).click();
  await expect(own.getByRole("heading", { name: customer.project, level: 1 })).toBeVisible();
  await expect(own.getByText("Ready", { exact: true }).first()).toBeVisible({ timeout: 90_000 });
  const { accounts } = await call<{ accounts: { name: string; uid: number }[] }>(
    page,
    "hosting.v1.HostingService/ListAccounts",
    {},
  );
  const at = [customer.project, String(accounts.find((a) => a.name === customer.project)?.uid)];

  // Their domain is at another provider, in the made-up internet of the checks.
  systemCheck("dns-world", ...at);
  begun = Date.now(); // that was not part of the way
  await openSection(own, "Domains");
  await own.getByRole("button", { name: "Add a domain" }).click();
  await own.getByLabel("Domain", { exact: true }).fill(customer.domain);
  await own.getByRole("button", { name: "Look for its records" }).click();
  await own
    .getByRole("button", { name: `Add ${customer.domain} with 6 records` })
    .click({ timeout: 60_000 });
  const heading = (level: 1 | 2 | 3) =>
    own.getByRole("heading", { name: customer.domain, exact: true, level }).locator("..");
  await expect(
    own
      .getByRole("heading", { name: customer.domain, exact: true })
      .locator("..")
      .getByText("Ready", { exact: true }),
  ).toBeVisible({ timeout: 4 * 60_000 });
  systemCheck("dns-lead", ...at, customer.domain, "here"); // what they do at the registrar
  await expect(async () => {
    await own.getByRole("button", { name: "Look again" }).click();
    await expect(own.getByRole("heading", { name: "This domain leads here" })).toBeVisible({
      timeout: 3_000,
    });
  }).toPass({ timeout: 60_000 });
  done("Their project, and the DNS of their domain");

  await openSection(own, "Apps");
  const catalogue = card(own, "App catalogue");
  await catalogue.getByRole("button", { name: "Install WordPress" }).click();
  const form = catalogue.getByRole("form", { name: "Install WordPress" });
  await form.getByLabel("Name", { exact: true }).fill(customer.site);
  await form.getByLabel("Domain", { exact: true }).fill(customer.domain);
  await form.getByLabel("Title", { exact: true }).fill(customer.name);
  await form.getByRole("button", { name: "Install WordPress" }).click();
  await expect(catalogue.getByText(/^WordPress is installed, at/)).toBeVisible({
    timeout: 15 * 60_000,
  });
  // The domain's record still leads to the old provider, until they say so. Its page is
  // still open.
  await openSection(own, "Domains");
  const records = card(own, "Records");
  await records.getByRole("button", { name: `Lead ${customer.domain} here` }).click();
  await records
    .getByRole("region", { name: "Changes" })
    .getByRole("button", { name: "Save" })
    .click();
  await expect(records.getByRole("list", { name: "Records added for sites" })).toContainText(
    `for the site ${customer.site}`,
  );
  systemCheck("dns-certificate", ...at, customer.domain, customer.domain, customer.name);
  done("WordPress on it, with a certificate");

  await openSection(own, "Email");
  await own.getByRole("button", { name: "Add a domain" }).click();
  await own.getByLabel("Domain", { exact: true }).fill(customer.domain);
  await own.getByRole("button", { name: "Add the domain" }).click();
  await expect(heading(2).getByText("Ready", { exact: true })).toBeVisible({ timeout: 6 * 60_000 });
  await own.getByRole("button", { name: "Add a mailbox" }).click();
  const mailbox = own.getByRole("form", { name: "New mailbox" });
  await mailbox.getByLabel("Name", { exact: true }).fill("anna");
  await mailbox.getByRole("button", { name: "Create the mailbox" }).click();
  const password = await own
    .getByRole("textbox", { name: "Password", exact: true })
    .inputValue({ timeout: 30_000 });
  await own.getByRole("button", { name: "Done", exact: true }).click();
  done("Their mail, with a mailbox");
  systemCheck("post-world", ...at, customer.domain);
  begun = Date.now();
  await own.getByRole("button", { name: "Let the mail come here…" }).click();
  await own.getByRole("button", { name: "Let it come here" }).click();
  const needed = own.getByRole("list", { name: "Records for mail", exact: true });
  await expect(async () => {
    await own.getByRole("button", { name: "Look again" }).click();
    await expect(own.getByRole("heading", { name: "Its mail comes here" })).toBeVisible();
    await expect(needed.getByText("Found", { exact: true })).toHaveCount(4);
  }).toPass({ timeout: 3 * 60_000 });
  done("Its mail comes here");
  // A mail program reads and sends, and others believe that it is from them.
  systemCheckFor(10, "post-first", ...at, customer.domain, "anna", password);

  // Nothing is left to do or to worry about for the host.
  await page.goto("/console");
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await expect(page.getByRole("list", { name: "Alerts", exact: true })).toHaveCount(0);
  const report = [
    "| From a new server to a customer's site and mail | Time |",
    "|---|---|",
    ...parts.map((p) => `| ${p.name} | ${clock(p.seconds)} |`),
    `| **Together** | **${clock(parts.reduce((sum, p) => sum + p.seconds, 0))}** |`,
    "",
  ].join("\n");
  console.log(`\n${report}`);
  if (settings.exitReport) appendFileSync(settings.exitReport, `${report}\n`);
});

test(`the server has ${count} projects, ${bad} of which behave badly`, async () => {
  test.skip(settings.crowdCheck === "", "IK_CROWD_CHECK is not set");
  test.setTimeout(60 * 60_000);
  crowd("crowd-names", count);

  const begun = Date.now();
  const since = () => `${((Date.now() - begun) / 1000).toFixed(0)} seconds`;
  const projects: string[] = [];
  // What a customer's project has.
  const { plans = [] } = await call<{ plans?: { id: string; name: string }[] }>(
    page,
    "plan.v1.PlanService/ListPlans",
    {},
  );
  const small = plans.find((p) => p.name === "Small");
  const limits = { cpuPercent: 100, memoryBytes: String(1 << 30), processes: 100 };
  const make = async (i: number) => {
    const name = `crowd${String(i).padStart(3, "0")}`;
    const made = await call<{ account: { id: string } }>(
      page,
      "hosting.v1.HostingService/CreateAccount",
      { name, ...(small ? { planId: small.id } : { limits }) },
    );
    await call(page, "hosting.v1.SiteService/CreateSite", {
      projectId: made.account.id,
      name: "web",
      kind: i % 5 === 0 ? "SITE_KIND_STATIC" : "SITE_KIND_PHP",
      domain: `${name}.innkeeper.test`,
    });
    projects.push(made.account.id);
  };
  // Four at a time, as somebody who moves in with everything.
  for (let i = 1; i <= count; i += 4) {
    await Promise.all([0, 1, 2, 3].filter((n) => i + n <= count).map((n) => make(i + n)));
  }
  console.log(`${count} projects are asked for after ${since()}`);
  await expect
    .poll(
      async () => {
        const list = await call<{ accounts: { name: string; state?: string }[] }>(
          page,
          "hosting.v1.HostingService/ListAccounts",
          {},
        );
        return states(list.accounts.filter((a) => a.name.startsWith("crowd")));
      },
      { timeout: 15 * 60_000, intervals: [5_000] },
    )
    .toEqual({ ACCOUNT_STATE_READY: count });
  console.log(`they are ready after ${since()}`);
  await expect
    .poll(
      async () => {
        const all: { state?: string }[] = [];
        for (const projectId of projects) {
          const r = await call<{ sites: { state?: string }[] }>(
            page,
            "hosting.v1.SiteService/ListSites",
            { projectId },
          );
          all.push(...r.sites);
        }
        return states(all);
      },
      { timeout: 10 * 60_000, intervals: [5_000] },
    )
    .toEqual({ SITE_STATE_READY: count });
  console.log(`their sites are ready after ${since()}`);

  // The staff's pages have all of them.
  for (const [address, name] of [
    ["/panel", `crowd${String(count).padStart(3, "0")}`],
    ["/console/accounts", "crowd001"],
    ["/console/advice", "Advice"],
    ["/console", "Overview"],
  ] as const) {
    const t = Date.now();
    await page.goto(address);
    await expect(page.getByText(name).first()).toBeVisible({ timeout: 10_000 });
    console.log(`${address} takes ${Date.now() - t} ms`);
  }

  crowd("crowd-pages", count);
  crowd("crowd-rounds", count, bad);
  crowd("crowd-services", count);
});
