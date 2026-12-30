// SPDX-License-Identifier: AGPL-3.0-only

import { execFileSync } from "node:child_process";
import { appendFileSync, mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { expect, type Page, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { call, counted } from "../lib/api.ts";
import { confirmed, firstAdministrator, wizard } from "../lib/newcomer.ts";
import { entry, openSection } from "../lib/panel.ts";
import { addVirtualAuthenticator } from "../lib/passkey.ts";
import { settings } from "../lib/settings.ts";
import { sayWhoSells } from "../lib/shop.ts";
import { canCheckSystem, systemCheck, systemCheckFor } from "../lib/system.ts";

// The exit check of P4 (docs/p4-plan.md, ADR-0072): a host moves here with everything, as the
// guide has it (docs/admin/moving-your-business.md). On its old server are two hundred accounts
// of cPanel, and their clients are in a WHMCS. Both are made up, and are of one host. It needs a
// new server of its own, and its setup link.

const host = {
  name: "Ada Hosting GmbH",
  street: "Musterstraße 1",
  postcode: "10115",
  city: "Berlin",
  email: "hello@ada.example",
  phone: "+49 30 1234567",
};
const old = "old.iktest";
/** The host's own website, which is here before all others. */
const own = { project: "ours", site: "web", domain: "our-own.iktest" };
/** The plan of whoever resells. */
const agency = "Agency";
const registrar = { name: "host@example.com", password: "a-password" };
/** The scripts on the server want a project's name. */
const any = ["ours", "0"] as const;

/** What test/whmcs says of the host that it has made up. */
interface Mover {
  accounts: number;
  suspended: number;
  /** The clients whose accounts own others, by the user name. */
  resellers: Record<string, number>;
  resold: number;
  packages: string[];
  products: Record<string, string>;
  clients: number;
  /** In cents, by the client's number. */
  owes: Record<string, number>;
  credit: Record<string, number>;
  /** Each with the day on which it ends. */
  domains: string[];
  wrong: { Taken: string; TakenDomain: string; Tied: string; TiedDomain: string; Lost: number };
  lost: { number: number; email: string };
}
const day = new Date().toISOString().slice(0, 10);
const dump = join(mkdtempSync(join(tmpdir(), "ik-mover-")), "whmcs.sql.gz");
let mover: Mover;

/** The time that each part took. */
const parts: { name: string; seconds: number }[] = [];
let begun = Date.now();
function done(name: string) {
  parts.push({ name, seconds: (Date.now() - begun) / 1000 });
  begun = Date.now();
}
const clock = (seconds: number) => `${Math.floor(seconds / 60)} min ${Math.round(seconds % 60)} s`;
function report(more: string[]) {
  const all = parts.reduce((sum, p) => sum + p.seconds, 0);
  const lines = [
    "| A host with everything | Time |",
    "|---|---|",
    ...parts.map((p) => `| ${p.name} | ${clock(p.seconds)} |`),
    `| **Together** | **${clock(all)}** |`,
    ...more,
    "",
  ].join("\n");
  console.log(`\n${lines}`);
  if (settings.exitReport) appendFileSync(settings.exitReport, `${lines}\n`);
}

test.describe.configure({ mode: "serial" });

let page: Page;
/** The page of the old server. */
let serverUrl = "";

test.beforeAll(async ({ browser }) => {
  page = await (await browser.newContext()).newPage();
});

test("a new server is ready, with the host's own website", async () => {
  test.skip(
    settings.setupURL === "" || !canCheckSystem,
    "IK_SETUP_URL or IK_SYSTEM_CHECK is not set",
  );
  test.setTimeout(20 * 60_000);
  if (settings.installSeconds > 0) {
    parts.push({ name: "1. The installer", seconds: settings.installSeconds });
  }
  begun = Date.now();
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
  });
  await sayWhoSells(page, host);
  await ownWebsite();
  done("2. The setup, who sells, and the host's own website");
});

/** The first site brings the web server and PHP. */
async function ownWebsite() {
  await page.goto("/console/accounts");
  const form = page.locator("form").filter({
    has: page.getByRole("button", { name: "Create account" }),
  });
  await form.getByLabel("Name", { exact: true }).fill(own.project);
  await form.getByRole("button", { name: "Create account" }).click();
  await expect(entry(page, "Hosting accounts", own.project).getByText("Ready")).toBeVisible({
    timeout: 90_000,
  });
  await page.goto("/panel");
  await entry(page, "Projects", own.project).getByRole("link").first().click();
  await openSection(page, "Sites");
  const site = page.getByRole("form", { name: "New site" });
  await site.getByLabel("Site name").fill(own.site);
  await site.getByLabel("Domain", { exact: true }).fill(own.domain);
  await site.getByText("PHP", { exact: true }).click();
  await site.getByRole("button", { name: "Create site" }).click();
  await expect(entry(page, "Sites", own.site).getByText("Ready", { exact: true })).toBeVisible({
    timeout: 8 * 60_000,
  });
}

interface Account {
  user: string;
  domain: string;
  owns?: number;
  suspended?: boolean;
  notes?: { kind: string; text: string }[];
  move?: {
    id: string;
    state: string;
    problem?: string;
    comparison?: { state?: string; word?: string; problem?: string };
    switch?: { state?: string; problem?: string; here?: boolean; led?: boolean };
  };
}
/** The accounts of the old server as they are now. The page shows a hundred of them at a time. */
const accountsNow = async () => {
  const id = serverUrl.split("/").at(-1);
  const list = await call<{ accounts: Account[] }>(page, "moves.v1.OldServerService/GetOldServer", {
    id,
  });
  return list.accounts;
};
/** Waits until nothing is under way any more, and says how many are what. */
async function settled(minutes: number, what: (a: Account) => string, going: RegExp) {
  let now: Record<string, number> = {};
  await expect(async () => {
    now = counted(await accountsNow(), what);
    expect(Object.keys(now).filter((k) => going.test(k))).toEqual([]);
  }).toPass({ timeout: minutes * 60_000, intervals: [5_000] });
  return now;
}

test("two hundred accounts come from the old server, and are compared", async () => {
  test.skip(parts.length === 0, "there is no new server");
  test.setTimeout(70 * 60_000);
  mover = JSON.parse(
    execFileSync(
      fileURLToPath(new URL("../../../dist/tools/whmcs", import.meta.url)),
      ["mover", dump, day, String(settings.movers)],
      { encoding: "utf8" },
    ),
  );
  systemCheckFor(10, "source-host", ...any, day, String(mover.accounts));
  begun = Date.now();

  // The guide "Bring the accounts of a running cPanel server here", from its first step on.
  await page.goto("/console/moves");
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await page.getByLabel("Its name or address").fill(old);
  await confirmed(
    page,
    () => page.getByRole("button", { name: "Connect it" }).click(),
    page.getByRole("heading", { name: old }),
  );
  const [, fingerprint = ""] = systemCheck("source-fingerprint", ...any).split(" ");
  await expect(page.getByText(fingerprint, { exact: true })).toBeVisible();
  const line = await page.getByLabel("Line for authorized_keys", { exact: true }).inputValue();
  systemCheck("source-let", ...any, Buffer.from(line).toString("base64"));
  const accounts = page.getByRole("list", { name: "Accounts", exact: true });
  await confirmed(
    page,
    () => page.getByRole("button", { name: "It is the same: go on" }).click(),
    accounts,
  );
  serverUrl = page.url();
  await expect(page.getByLabel(`Choose all ${mover.accounts} of these`)).toBeVisible({
    timeout: 5 * 60_000,
  });
  done("3. The old server is connected, and says what is on it");

  const make = page.getByRole("button", { name: /^Make \d+ plans$/ });
  await make.click();
  await expect(make).toHaveCount(0);
  await expectAccessible(page, "an old server with two hundred accounts");
  await page.getByLabel("Accounts at once").selectOption("5");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await page.getByLabel(`Choose all ${mover.accounts} of these`).check();
  await page.getByRole("button", { name: `Bring ${mover.accounts} accounts here` }).click();
  await confirmed(
    page,
    () => page.getByRole("button", { name: "Put them into the queue" }).click(),
    page.getByText(`${mover.accounts} accounts are in the queue.`),
  );
  // One of them has a domain that is here already, so it waits. All others are here.
  const state = (a: Account) => a.move?.state ?? "there";
  const came = await settled(50, state, /there|LOOKING|MOVING|WAITING/);
  console.log(came);
  expect(came).toEqual({ MOVE_STATE_MOVED: mover.accounts - 1, MOVE_STATE_LOOKED: 1 });
  done("4. All accounts are here");
  systemCheckFor(5, "source-closed", ...any, mover.wrong.Taken);

  const word = (a: Account) =>
    [a.move?.comparison?.state, a.move?.comparison?.word].filter(Boolean).join(" ") || "nothing";
  // Over 99 of 100 sites are the same here. One is worse, as its site only works over there, and
  // whoever is suspended has no site to compare.
  const compared = await settled(30, word, /STATE_WAITING|STATE_COMPARING/);
  console.log(compared);
  const { suspended, wrong } = mover;
  expect(compared).toMatchObject({ [`${finished}_WORSE`]: 1, COMPARISON_STATE_FAILED: suspended });
  const same = compared[`${finished}_SAME`] ?? 0;
  expect(same / (mover.accounts - suspended - 2)).toBeGreaterThan(0.99);
  const worse = (await accountsNow()).find((a) => word(a) === `${finished}_WORSE`);
  expect(worse?.user).toBe(wrong.Tied);
  done("5. They are compared");

  // The one that waits comes without the domain that the host has here.
  await listed("decide");
  await accounts.getByRole("link", { name: `Show it: ${wrong.Taken}` }).click();
  await page.getByRole("button", { name: `Leave it out: ${wrong.TakenDomain}` }).click();
  await confirmed(
    page,
    () => page.getByRole("button", { name: `Move ${wrong.Taken} here` }).click(),
    page.getByRole("heading", { name: "The old server and this one" }),
  );
  await settled(10, state, /LOOK|MOVING|WAITING/);
  await settled(10, word, /nothing|STATE_WAITING|STATE_COMPARING/);
  done("6. The one with a domain that was here already");
});

const finished = "COMPARISON_STATE_COMPARED COMPARISON_WORD";

/** Shows some of the accounts of the old server. */
async function listed(what: string) {
  await page.goto(serverUrl);
  await page.getByLabel("Show", { exact: true }).selectOption(what);
}

test("the accounts are switched over, and the old server leads here", async () => {
  test.skip(mover === undefined, "no accounts came");
  test.setTimeout(150 * 60_000);
  begun = Date.now();
  const switching = (a: Account) =>
    [a.move?.switch?.state, a.move?.switch?.here ? "here" : ""].filter(Boolean).join(" ") || "no";
  const all = page.getByLabel(`Choose all ${mover.accounts} of these`);
  await listed("here");
  await all.check();
  await confirmed(
    page,
    () => page.getByRole("button", { name: `Get ${mover.accounts} ready for the switch` }).click(),
    page.getByText("Their DNS records get ready, one account after the other."),
  );
  const ready = await settled(30, switching, /WAITING|RUNNING/);
  expect(ready).toEqual({ SWITCH_STATE_DONE: mover.accounts });
  done("7. The records get ready");

  await listed("here");
  await all.check();
  await page.getByRole("button", { name: `Switch ${mover.accounts} accounts over` }).click();
  await page.getByRole("button", { name: "Switch over now" }).click();
  await expect(
    page.getByText(`${mover.accounts - 1} accounts are switched over, a few at a time.`),
  ).toBeVisible({ timeout: 60_000 });
  // Nobody wants visitors on a site that is worse here. The list says so.
  await expect(page.getByText(new RegExp(`^${mover.wrong.Tied}: A site is worse`))).toBeVisible();
  const over = await settled(120, switching, /WAITING|RUNNING/);
  console.log(over);
  expect(over).toEqual({ "SWITCH_STATE_DONE here": mover.accounts - 1, SWITCH_STATE_DONE: 1 });
  done("8. All are switched over, but for one");
  await expectAccessible(page, "an old server whose accounts have moved");
  systemCheckFor(10, "source-moved", ...any, mover.wrong.Tied, mover.wrong.TakenDomain);
});

/** A client of the WHMCS who is here, or is to come. */
interface OldMover {
  number: string;
  state: string;
  problem?: string;
  customerId?: string;
  customerName?: string;
}
interface OldClient {
  number: string;
  email: string;
  text?: string;
}
interface Balance {
  owed?: { units?: string };
  credit?: { units?: string };
}
const cents = (all: Balance[], what: keyof Balance) =>
  all.reduce((sum, b) => sum + Number(b[what]?.units ?? 0), 0);

test("their clients come from WHMCS, and owe and have what it says", async () => {
  test.skip(mover === undefined, "no accounts came");
  test.setTimeout(40 * 60_000);
  systemCheck("old-registered", ...any, ...mover.domains.flatMap((d) => d.split(" ")));
  systemCheck("old-mover", ...any, day, String(mover.accounts));
  begun = Date.now();
  const billing = "oldbilling.v1.OldBillingService";

  // Domains are in the host's account at a registrar, and each ending has a price.
  await page.goto("/console/sales/domains");
  await page.getByRole("button", { name: "Connect Openprovider…" }).click();
  const connect = page.getByRole("form", { name: "Connect Openprovider" });
  await connect.getByLabel("Name").fill(registrar.name);
  await connect.getByLabel("Password").fill(registrar.password);
  await confirmed(
    page,
    () => connect.getByRole("button", { name: "Connect" }).click(),
    page.getByText("Ada Hosting GmbH (4711)"),
  );
  const add = page.getByRole("form", { name: "Add endings" });
  await add.getByLabel("Add endings").fill(".de .com .eu");
  await add.getByRole("button", { name: "Add" }).click();
  await expect(page.getByText(/^Added: /)).toBeVisible({ timeout: 20_000 });
  const propose = page.getByRole("form", { name: "Propose prices" });
  await propose.getByLabel("On top, in percent").fill("35");
  await propose.getByRole("button", { name: "Propose prices" }).click();
  await page.getByRole("button", { name: "Save the prices" }).click();
  await expect(page.getByRole("button", { name: "Put 3 on sale" })).toBeVisible();
  // Innkeeper sees at once which of them are there.
  await expect(async () => {
    const got = await call<{ domains?: unknown[] }>(
      page,
      "domain.v1.SoldDomainService/ListUnsoldDomains",
      {},
    );
    expect(got.domains ?? []).toHaveLength(mover.domains.length);
  }).toPass({ timeout: 60_000 });

  // Whoever resells there does so here.
  await page.goto("/console/resellers");
  const plan = page.getByRole("form", { name: "New plan for resellers" });
  await plan.getByLabel("Name", { exact: true }).fill(agency);
  await plan.getByLabel("Customers").fill("100");
  await plan.getByLabel("Projects").fill("100");
  await plan.getByLabel("Disk space (GiB)").fill("500");
  await plan.getByRole("button", { name: "Create plan" }).click();
  await expect(entry(page, "Plans for resellers", agency)).toBeVisible();

  // The try: what would become of them all.
  await page.goto("/console/sales/whmcs");
  const file = page.getByLabel("Dump of the database");
  await confirmed(
    page,
    () => file.setInputFiles(dump),
    page.getByText(/^Innkeeper understands how your WHMCS reckons/),
  );
  // Products have found their plans by the names of cPanel's packages. Only a person can say what a reseller gets.
  for (const [name, kind] of Object.entries(mover.products)) {
    if (kind !== "reselleraccount") continue;
    const box = page.getByRole("combobox", { name: `What ${name} becomes`, exact: true });
    await box.selectOption({ label: agency });
    await expect(
      page.getByText("It becomes a new product with a plan for resellers."),
    ).toBeVisible();
  }
  await page.getByText("Ask it…", { exact: true }).click();
  const form = page.getByRole("form", { name: "Ask WHMCS" });
  await form.getByLabel("Address of WHMCS").fill("https://billing.iktest:9444/");
  await form.getByLabel("Identifier").fill("asks");
  await form.getByLabel("Secret").fill("only-for-clients");
  await form.getByLabel("It may be a machine in a private network").check();
  await confirmed(
    page,
    () => form.getByRole("button", { name: "Ask for each client" }).click(),
    page.getByText(`${mover.clients} of ${mover.clients} clients owe and have what WHMCS says`),
  );
  // Something is to be decided for one client alone: their account is nowhere.
  const shown = async (what: string) =>
    call<{ clients?: OldClient[]; all?: number }>(page, `${billing}/ListOldClients`, {
      shown: `OLD_CLIENTS_SHOWN_${what}`,
    });
  const open = await shown("TO_DECIDE");
  expect((open.clients ?? []).map((c) => Number(c.number))).toEqual([mover.lost.number]);
  done("9. The try with the database of WHMCS");

  // WHMCS is stopped, and the last database is read.
  await page.getByText("The move", { exact: true }).click();
  await page.getByLabel(/^The job with cron\.php/).check();
  await page.getByLabel(/^WHMCS is in maintenance mode/).check();
  await confirmed(
    page,
    () => page.getByRole("button", { name: "WHMCS is stopped" }).click(),
    page.getByText(/^On .*, says Ada Example\./),
  );
  await confirmed(page, () => file.setInputFiles(dump), page.getByText(/^It came on /));

  // All who can come do, at once.
  const { ready = 0 } = await call<{ ready?: number }>(page, `${billing}/ReadOldMove`, {});
  await page.getByText(`All ${ready} who can come`).click();
  await page.getByRole("button", { name: `Bring ${ready} clients…` }).click();
  await page.getByRole("button", { name: `Bring all ${ready}` }).click();
  const movers = async () => {
    const all: OldMover[] = [];
    for (let after = "0", more = true; more; more = after !== "0") {
      const got = await call<{ movers?: OldMover[]; next?: string }>(
        page,
        `${billing}/ListOldMovers`,
        { after },
      );
      all.push(...(got.movers ?? []));
      after = got.next ?? "0";
    }
    return all;
  };
  await expect(async () => {
    const now = counted(await movers(), (m) => m.state);
    expect(now).toEqual({ OLD_MOVER_STATE_HERE: ready });
  }).toPass({ timeout: 20 * 60_000, intervals: [3_000] });
  done("10. Their clients are here");

  // Each of them owes and has what WHMCS says, to the cent.
  const here = await movers();
  const odd: string[] = [];
  for (const m of here) {
    const { balances = [] } = await call<{ balances?: Balance[] }>(
      page,
      "billing.v1.PaymentService/ReadAccount",
      { customerId: m.customerId },
    );
    // What they had there has paid what was open.
    const is = cents(balances, "owed") - cents(balances, "credit");
    const was = (mover.owes[m.number] ?? 0) - (mover.credit[m.number] ?? 0);
    if (is !== was) odd.push(`${m.number}: ${is} instead of ${was}`);
  }
  expect(odd).toEqual([]);

  // The accounts of the resellers' customers, whom WHMCS does not know, go to them.
  await page.goto(serverUrl);
  for (const [user, number] of Object.entries(mover.resellers)) {
    const whose = here.find((m) => Number(m.number) === number)?.customerName ?? "nobody";
    await page.getByLabel(`Who ${user} is here`).selectOption({ label: whose });
    const give = page.getByRole("form", { name: `Give the accounts of ${user} to a reseller` });
    await confirmed(
      page,
      () => give.getByRole("button", { name: /^Give them / }).click(),
      page.getByText(new RegExp(`${user}.* with a reseller\\.`)),
    );
  }
  done("11. The resellers get their customers");

  // What the host can send to whoever makes Innkeeper says how it went, and names nobody (ADR-0072).
  const names = new Set<string>();
  for (const a of await accountsNow()) for (const n of [a.user, a.domain]) names.add(n);
  for (const m of here) names.add(m.customerName ?? "");
  const words = [...names]
    .flatMap((n) => n.toLowerCase().split(/[^a-z0-9]+/))
    .filter((w) => w.length > 4 && w !== "iktest");
  expect(words.length).toBeGreaterThan(mover.accounts);
  const without = async () => {
    await page.getByRole("button", { name: "Write the report" }).click();
    const text = await page.getByRole("region", { name: "The report" }).innerText();
    expect(words.filter((w) => text.toLowerCase().includes(w))).toEqual([]);
    return text;
  };
  expect(await without()).toContain(`Accounts: ${mover.accounts}`);
  await page.goto("/console/sales/whmcs");
  expect(await without()).toContain(`Clients who are here: ${here.length}`);
  done("12. Two reports without names");
  report(["", `${mover.accounts} accounts, ${mover.clients} clients: ${here.length} are here.`]);
});
