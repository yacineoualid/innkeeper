// SPDX-License-Identifier: AGPL-3.0-only

import { execSync } from "node:child_process";
import { appendFileSync } from "node:fs";
import { expect, type Page, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { firstAdministrator, wizard } from "../lib/newcomer.ts";
import {
  addSite,
  addsApp,
  allBackups,
  allFiles,
  closeSide,
  goToProject,
  newSite,
  openRunning,
  openSection,
  openSite,
  paste,
  runs,
  siteIsUp,
} from "../lib/panel.ts";
import { addVirtualAuthenticator } from "../lib/passkey.ts";
import { openServer, rule } from "../lib/servers.ts";
import { settings } from "../lib/settings.ts";

// The exit check of P1 (docs/p1-plan.md, ADR-0030): from a new server, a
// developer runs WordPress, a Laravel app, a Node.js app and a Compose app with
// HTTPS and nightly backups. The test goes the way of the guide "Your first
// server" (docs/admin/first-server.md), and changes when the guide does.
//
// It needs a new server and its setup link, and nothing else: so it runs
// against a rented server too (docs/testing.md).

/** For the whole way, with the installer. A person has to read, and has 15. */
const limitMinutes = 8;

const project = "shop";

/** What a newcomer writes for a first Node.js app. */
const nodeApp = `const http = require("node:http");
http
  .createServer((req, res) => res.end("Hello from Node.js " + process.version))
  .listen(process.env.PORT, process.env.HOST);
`;

/** An app with a database, as such files are published. */
const compose = `services:
  web:
    image: ${settings.images}/nginx:1.29-alpine
    ports:
      - "8080:80"
    depends_on:
      - db
  db:
    image: ${settings.images}/postgres:17-alpine
    environment:
      POSTGRES_PASSWORD: \${DB_PASSWORD}
    volumes:
      - data:/var/lib/postgresql/data
volumes:
  data:
`;

/** How long each part took. */
const parts: { name: string; seconds: number }[] = [];
let begun = 0;
function done(name: string) {
  const now = Date.now();
  parts.push({ name, seconds: (now - begun) / 1000 });
  begun = now;
}

/** What each site answered, to compare with later. */
const sites: { name: string; address: string; words: RegExp }[] = [];

test.describe.configure({ mode: "serial" });

/** One for all tests: it stays signed in. */
let page: Page;
test.beforeAll(async ({ browser }) => {
  page = await (await browser.newContext()).newPage();
});

test("a new server runs four apps, with HTTPS and nightly backups", async () => {
  test.skip(settings.setupURL === "", "IK_SETUP_URL is not set");
  // Longer than the limit, to see how long it takes when it takes too long.
  test.setTimeout(25 * 60_000);
  begun = Date.now();
  if (settings.installSeconds > 0) {
    parts.push({ name: "The installer", seconds: settings.installSeconds });
  }
  await addVirtualAuthenticator(page);

  await firstAdministrator(page);
  await wizard(page);
  await newProject(page);
  done("The wizard, and a project");

  await fromCatalogue(page, "WordPress", "press");
  await visit(page, "WordPress", /wp-content/);
  done("WordPress, with Apache, PHP and MariaDB");

  await fromCatalogue(page, "Laravel", "lara");
  await visit(page, "Laravel", /laravel\.com\/docs/);
  done("Laravel, with its worker and scheduler");

  await uploadNodeApp(page);
  await newProcess(page, "hello");
  await appSite(page, "hello", /^hello/);
  await visit(page, "Node.js", /^Hello from Node\.js v\d+/);
  done("A Node.js app, with its file through the panel");

  await newContainerApp(page, "shelf");
  await appSite(page, "shelf", /^shelf: web/);
  await visit(page, "Compose", /Welcome to nginx/);
  done("A Compose app, with Podman, nginx and PostgreSQL");

  await backUp(page);
  done("The first backup");

  // Nothing is left to do or to worry about but what a newcomer is told.
  await page.goto("/console");
  await expect(page.getByText(/backed up every night, and nothing is wrong/)).toBeVisible();
  await expect(page.getByRole("list", { name: "Problems with backups" })).toHaveCount(0);
  await page.goto("/console/needs");
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await expect(page.getByRole("list", { name: "Alerts", exact: true })).toHaveCount(0);

  const total = parts.reduce((sum, p) => sum + p.seconds, 0);
  const report = [
    "| The exit check | Time |",
    "|---|---|",
    ...parts.map((p) => `| ${p.name} | ${clock(p.seconds)} |`),
    `| **Together** | **${clock(total)}** |`,
    "",
  ].join("\n");
  console.log(`\n${report}`);
  await test.info().attach("times.md", { body: report, contentType: "text/markdown" });
  if (settings.exitReport) appendFileSync(settings.exitReport, `${report}\n`);
  expect(total, `the way took ${clock(total)}`).toBeLessThan(limitMinutes * 60);
});

test("all of it still runs after a restart or an update of the server", async () => {
  test.skip(settings.then === "" || sites.length < 4, "IK_THEN is not set, or no apps run");
  test.setTimeout(20 * 60_000);
  execSync(settings.then, { stdio: "inherit", timeout: 10 * 60_000 });
  await allAnswer();
});

// ADR-0031: turned on in the console, which restarts the server; then one
// project is stopped at its limit, and people are told.
test("disk limits come on with a restart from the console, and hold", async () => {
  test.skip(settings.back === "" || sites.length < 4, "IK_BACK is not set, or no apps run");
  test.setTimeout(25 * 60_000);
  await openServer(page, "What it does");
  const limits = rule(page, "Disk limits");
  await limits.getByRole("button", { name: "Turn disk limits on" }).click();
  await usePasskeyIfAsked();
  // On Ubuntu it installs a package, and builds the initramfs again.
  const restart = limits.getByRole("button", { name: "Restart the server…" });
  await expect(restart).toBeEnabled({ timeout: 8 * 60_000 });
  await restart.click();
  await page.getByRole("button", { name: "Restart it now" }).click();
  await usePasskeyIfAsked();
  await expect(page.getByText("The server restarts", { exact: true })).toBeVisible();
  execSync(settings.back, { stdio: "inherit", timeout: 10 * 60_000 });
  // The page finds out by itself.
  await expect(limits.getByText("No project takes more than it may")).toBeVisible({
    timeout: 5 * 60_000,
  });
  await allAnswer();

  await page.goto("/console/accounts");
  const account = page.getByRole("list", { name: "Hosting accounts" }).getByRole("listitem");
  const space = account.getByText(/^Disk space: /);
  // Its files are counted once, and measured with the next minute.
  await expect(space).toHaveText(/^Disk space: [\d.]+ [KMG]iB, no limit$/, { timeout: 5 * 60_000 });
  const [, amount = "", unit = ""] =
    /: ([\d.]+) ([KMG])iB/.exec((await space.textContent()) ?? "") ?? [];
  const used = Number(amount) / { K: 1024 ** 2, M: 1024, G: 1 }[unit as "K" | "M" | "G"];
  const limit = Math.ceil((used + 0.1) * 4) / 4;
  await account.getByRole("button", { name: `Change limits of ${project}` }).click();
  const form = page.getByRole("form", { name: `Limits of ${project}` });
  await form.getByLabel("Disk space (GiB)").fill(String(limit));
  await form.getByRole("button", { name: "Save limits" }).click();
  const written = limit < 1 ? `${limit * 1024} MiB` : `${limit.toFixed(1)} GiB`;
  await expect(space).toHaveText(new RegExp(` of ${written}$`));
  await expect(account.getByText("Ready", { exact: true })).toBeVisible({ timeout: 60_000 });

  const press = new URL(sites[0]?.address ?? "").hostname;
  execSync(`${settings.quotaCheck} project ${project} ${press} press shelf web db`, {
    stdio: "inherit",
    timeout: 5 * 60_000,
  });
  // The project is full now. Its sites are still read, and people hear of it.
  await allAnswer();
  await page.goto("/console/needs");
  const alerts = page.getByRole("list", { name: "Alerts", exact: true });
  await expect(alerts.getByText(`The project ${project} is full`)).toBeVisible({
    timeout: 4 * 60_000,
  });
  await alerts.getByRole("link", { name: project, exact: true }).click();
  await expect(page.getByText(/^Uploads, sign-ins and updates fail/)).toBeVisible();
  execSync(`${settings.quotaCheck} project-clean ${project}`, { stdio: "inherit" });
  await expect(page.getByText(`The project ${project} is full`)).toHaveCount(0, {
    timeout: 5 * 60_000,
  });
});

// ADR-0033: a forged release, one whose control plane cannot start, and a good
// one, each installed with a click (test/server/releases.sh).
test("updates are installed from the console, and go back if they fail", async () => {
  test.skip(settings.updates === "" || sites.length < 4, "IK_UPDATES is not set, or no apps run");
  test.setTimeout(30 * 60_000);
  const onServer = (...args: string[]) =>
    execSync(`${settings.updates} ${args.join(" ")}`, { stdio: "inherit", timeout: 5 * 60_000 });
  onServer("start");
  await allAnswer();
  onServer("refuses");

  await offered(onServer, "99.0.2");
  await knowsOfHoles();
  await page.goto("/console/updates");
  await install("99.0.2");
  const update = page.getByRole("heading", { name: /^Update to 99\./ });
  await expect(update).toHaveText("Update to 99.0.2", { timeout: 5 * 60_000 });
  await expect(page.getByText("Nothing was changed", { exact: true })).toBeVisible();
  await expect(page.getByText(/^The signature is not of Innkeeper's release/)).toBeVisible();
  onServer("check", "before");

  await offered(onServer, "99.0.3");
  await install("99.0.3");
  await expect(update).toHaveText("Update to 99.0.3", { timeout: 10 * 60_000 });
  await expect(
    page.getByText("It did not work, and the version before runs again", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText(/^innkeeper-core did not start: /)).toBeVisible();
  onServer("check", "before");
  await allAnswer();

  await offered(onServer, "99.0.1");
  await expect(page.getByText("99.0.1 closes a hole that your version has")).toBeVisible();
  // What another tab would show, whose page is of the version before.
  const other = await page.context().newPage();
  await other.goto("/console/servers");
  await install("99.0.1");
  // The page loads itself anew, and is of the new version then.
  await expect(page.getByText("99.0.1 runs here. There is nothing newer.")).toBeVisible({
    timeout: 10 * 60_000,
  });
  await expect(page.getByText(/, by Ada Example$/)).toBeVisible({
    timeout: 5 * 60_000,
  });
  await expect(page.getByText("Newest version", { exact: true })).toBeVisible();
  await expect(other.getByText("The panel was updated")).toBeVisible({ timeout: 60_000 });
  await other.close();
  onServer("check", "99.0.1");
  await allAnswer();
});

/**
 * With the releases comes a list of known holes (ADR-0089), which ik-update checks on the server. By this one,
 * every WordPress has a hole. The site is read when its page opens.
 */
async function knowsOfHoles() {
  await goToProject(page, project);
  await openSite(page, "press");
  const card = page.getByRole("region", { name: "WordPress of press" });
  await expect(card.getByText(/^WordPress \S+ has a hole that anybody can use$/)).toBeVisible({
    timeout: 90_000,
  });
  await expect(
    card.getByText(/^Anybody can run programs of their own in the site\. /),
  ).toBeVisible();
  await expectAccessible(page, "a hole that anybody can use");
  await page.goto("/console/wordpress");
  await expect(
    page
      .getByRole("list", { name: "WordPress sites" })
      .getByRole("listitem")
      .filter({ hasText: "press" }),
  ).toContainText("A hole that anybody can use");
}

/** Has the server's releases be one, and the console find it. */
async function offered(onServer: (...args: string[]) => void, version: string) {
  onServer("offer", version);
  await page.goto("/console/updates");
  const look = page.getByRole("button", { name: "Look now" });
  // Within ten seconds of a question, it does not ask again.
  await expect(async () => {
    await look.click();
    await expect(page.getByText(new RegExp(`\\b${version} is there\\.$`))).toBeVisible({
      timeout: 3_000,
    });
  }).toPass({ timeout: 60_000 });
  // The list of known holes is asked for, too.
  await expect(look).toBeEnabled({ timeout: 30_000 });
}

/** Installs an update, as people do. */
async function install(version: string) {
  await page.getByRole("button", { name: `Install ${version}…` }).click();
  const dialog = page.getByRole("dialog", { name: `Install Innkeeper ${version}` });
  await expect(dialog.getByRole("checkbox", { name: /^Do not back up/ })).not.toBeChecked();
  await dialog.getByRole("button", { name: "Install it now" }).click();
  await usePasskeyIfAsked();
  await expect(dialog).toHaveCount(0);
  await expect(
    page.getByRole("heading", { name: `Innkeeper ${version} is being installed` }),
  ).toBeVisible();
}

/** Confirms with the passkey, if the console wants that again. */
async function usePasskeyIfAsked() {
  const dialog = page.getByRole("dialog", { name: "Confirm it is you" });
  try {
    await dialog.waitFor({ timeout: 2_000 });
  } catch {
    return;
  }
  await dialog.getByRole("button", { name: "Use passkey" }).click();
}

/** Every site answers as it did, and so does the console. */
async function allAnswer() {
  for (const site of sites) {
    await expect(async () => {
      const res = await page.goto(site.address, { timeout: 20_000 });
      expect(res?.status(), site.address).toBe(200);
      expect(await res?.text()).toMatch(site.words);
    }).toPass({ timeout: 5 * 60_000 });
  }
  await expect(async () => {
    expect((await page.goto("/console", { timeout: 20_000 }))?.status()).toBe(200);
  }).toPass({ timeout: 60_000 });
}

function clock(seconds: number): string {
  const s = Math.round(seconds);
  return s < 60 ? `${s} s` : `${Math.floor(s / 60)} min ${s % 60} s`;
}

/** The domain for a site, if the test was given one; else the site gets a free name. */
function domainOf(name: string): string {
  return settings.siteDomain ? `${name}.${settings.siteDomain}` : "";
}

async function newProject(page: Page) {
  await page.goto("/panel");
  await page.getByLabel("Name", { exact: true }).fill(project);
  await page.getByRole("button", { name: "Create project" }).click();
  await expect(page.getByRole("heading", { name: project, level: 1 })).toBeVisible();
}

/** Installs an app from the catalogue, and waits until it is there. */
async function fromCatalogue(page: Page, app: string, name: string) {
  await addSite(page, {
    kind: app,
    name,
    domain: domainOf(name),
    title: app === "WordPress" ? "Ada's shop" : undefined,
  });
  found = await siteIsUp(page, 15 * 60_000);
}

/** The address of the site that was made last. */
let found = "";

/**
 * Opens that site in a tab of its own: the browser must trust its certificate
 * by itself, as a visitor's does. The first one may take a moment.
 */
async function visit(page: Page, name: string, words: RegExp) {
  const address = found;
  expect(address).toMatch(/^https:\/\//);
  const tab = await page.context().newPage();
  try {
    await expect(async () => {
      const res = await tab.goto(address, { timeout: 20_000 });
      expect(res?.status(), address).toBe(200);
      expect(await res?.text(), address).toMatch(words);
      const certificate = await res?.securityDetails();
      console.log(`${name}: ${address}, with a certificate from ${certificate?.issuer}`);
    }).toPass({ timeout: 3 * 60_000 });
  } finally {
    await tab.close();
  }
  sites.push({ name, address, words });
}

/** Makes a folder in the file manager and uploads the app's one file into it. */
async function uploadNodeApp(page: Page) {
  const files = await allFiles(page);
  await files.getByRole("button", { name: "New folder" }).click();
  await page.getByRole("dialog").getByLabel("Name").fill("hello");
  await page.getByRole("dialog").getByRole("button", { name: "Create folder" }).click();
  await files.getByRole("button", { name: "hello, folder" }).click();
  await expect(files.getByText("There is nothing in this folder yet.")).toBeVisible();
  await files.getByLabel("Files to upload").setInputFiles({
    name: "server.js",
    mimeType: "text/javascript",
    buffer: Buffer.from(nodeApp),
  });
  await expect(files.getByRole("button", { name: "server.js, file" })).toBeVisible();
}

async function newProcess(page: Page, name: string) {
  await openSection(page, "Apps");
  const form = await addsApp(page, "own");
  await form.getByLabel("Runtime").selectOption({ label: "Node.js 22" });
  await form.getByLabel("Folder").fill(name);
  await form.getByLabel("Name", { exact: true }).fill(name);
  await form.getByLabel("Command", { exact: true }).fill("node server.js");
  await form.getByRole("button", { name: "Add it" }).click();
  await expect(form).toHaveCount(0);
  await expect(runs(page, name).getByText("Runs", { exact: true })).toBeVisible({
    timeout: 5 * 60_000,
  });
}

async function newContainerApp(page: Page, name: string) {
  await openSection(page, "Apps");
  const form = await addsApp(page, "compose");
  await form.getByLabel("Name", { exact: true }).fill(name);
  await form.getByRole("textbox", { name: "Compose file" }).click();
  await paste(page, compose);
  await form.getByLabel("DB_PASSWORD", { exact: true }).fill(crypto.randomUUID());
  await form.getByRole("button", { name: "Add it" }).click();
  await expect(form).toHaveCount(0);
  await openRunning(page, name);
  for (const service of ["db", "web"]) {
    await expect(
      page
        .getByRole("list", { name: `Services of ${name}` })
        .locator(":scope > li")
        .filter({ has: page.getByRole("button", { name: `Logs of ${service} in ${name}` }) })
        .getByText("Running", { exact: true }),
    ).toBeVisible({ timeout: 10 * 60_000 });
  }
  await closeSide(page);
}

/** Makes a site that leads to an app of the project. */
async function appSite(page: Page, name: string, app: RegExp) {
  const domain = domainOf(name);
  const form = await newSite(page, {
    kind: "An app that runs here",
    name,
    domain,
    www: domain ? false : undefined,
  });
  const select = form.getByLabel("Which one answers");
  const option = (await select.locator("option").allTextContents()).find((o) => app.test(o)) ?? "";
  await select.selectOption({ label: option });
  await form.locator('button[type="submit"]').click();
  found = await siteIsUp(page, 3 * 60_000);
}

/** The nightly backup is on; one by hand shows that it will work. */
async function backUp(page: Page) {
  await openSection(page, "Backups");
  await expect(page.getByRole("switch", { name: "Back up every night" })).toBeChecked();
  await page.getByRole("button", { name: "Back up now" }).click();
  const first = (await allBackups(page)).first();
  await expect(first.getByText("Done", { exact: true })).toBeVisible({ timeout: 10 * 60_000 });
}
