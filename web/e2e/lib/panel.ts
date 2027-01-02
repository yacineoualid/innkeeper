// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Locator, type Page } from "@playwright/test";

/** The sections of a project's page. */
export type Section =
  | "Overview"
  | "Sites"
  | "Domains"
  | "Email"
  | "Apps"
  | "Databases"
  | "Security"
  | "Files"
  | "Backups";

/** Opens the first page of whoever has one project: that project, without a list to choose from. */
export async function goToOnlyProject(page: Page) {
  await page.goto("/panel");
  await expect(page).toHaveURL(/\/panel\/projects\/[\w-]+$/);
}

/** What says which project is open: the staff have it above the page, and customers in the menu. */
export function openedProject(page: Page, name: string): Locator {
  return page
    .getByRole("heading", { name, level: 1, exact: true })
    .or(page.getByRole("group", { name: "Where you are" }).getByText(name, { exact: true }))
    .or(page.getByRole("button", { name: new RegExp(`^${name}\\b.*Go to another one$`) }))
    .first();
}

/** Opens a project from the first page of the panel. Whoever has only that one is led to it. */
export async function goToProject(page: Page, name: string) {
  const there = openedProject(page, name);
  const link = page
    .getByRole("list", { name: /^Projects/ })
    .getByRole("link", { name, exact: true });
  await page.goto("/panel");
  // The menu names the project that was open last, also beside the list. So the address says where one is.
  const led = /\/panel\/projects\/[\w-]+$/;
  await expect.poll(async () => led.test(page.url()) || (await link.isVisible())).toBe(true);
  if (!led.test(page.url())) await link.click();
  await expect(page).toHaveURL(led);
  await expect(there).toBeVisible();
}

/** What customers call a section, in their menu, and its tab if it is one of two. */
const inMenu: Partial<Record<Section, string[]>> = {
  Overview: ["Home"],
  Apps: ["Apps and databases", "Apps"],
  Databases: ["Apps and databases", "Databases"],
};

/**
 * Opens a section of the project: the staff have them above its page, and customers in the menu. What is in
 * the others is out of sight, and not found.
 */
export async function openSection(page: Page, section: Section) {
  const own = page.getByRole("navigation", { name: "Customer panel" });
  const above = page.getByRole("navigation", { name: /^Sections of / });
  const staff = page.getByRole("navigation", { name: "Admin console" });
  await expect(own.or(staff)).toBeVisible();
  const [first = section, tab] = (await own.isVisible()) ? (inMenu[section] ?? [section]) : [];
  const steps = (await own.isVisible())
    ? [own.getByRole("link", { name: first, exact: true })]
    : [above.getByRole("link", { name: section, exact: true })];
  if (tab) steps.push(above.getByRole("link", { name: tab, exact: true }));
  for (const link of steps) {
    await link.click();
    await expect(link).toHaveAttribute("aria-current", "page");
  }
}

/** What a site says once it is there: that it is up, if its server has asked it already. */
export const works = /^(Ready|Up)$/;

/** The same for a customer's site, whose domain somebody may have to show to be theirs first. */
export const isThere = /^(Ready|Up|Waits for you)$/;

/** The pages about a site, and what on its first one leads to each. */
const sitePages = {
  Address: null,
  "What it runs": null,
  "Updates of WordPress": null,
  "Who may come in": null,
  "Where old addresses lead": null,
  "Filter for attacks": null,
  "Pages for errors, and headers": null,
  "Parts that an app answers": null,
  "Who looks after it": null,
  "Fast pages": "How it works",
  Requests: "All requests, and how fast they were answered",
  Logs: "Read its logs",
};

/** Opens a site from the list of the open project, and there one of the pages about it. */
export async function openSite(page: Page, name: string, about?: keyof typeof sitePages) {
  const title = page.getByRole("heading", { level: 1 });
  await openSection(page, "Sites");
  await page
    .getByRole("list", { name: "Sites", exact: true })
    .getByRole("heading", { name, exact: true })
    .getByRole("link")
    .click();
  // While it is made, its page says how far it is.
  await expect(title).toHaveText(new RegExp(`^${name}( .*)?$`, "i"));
  if (!about) return;
  const by = sitePages[about];
  await (by
    ? page.getByRole("link", { name: by, exact: true })
    : page
        .getByRole("list", { name: "Settings" })
        .getByRole("link", { name: new RegExp(`^${about} `) })
  ).click();
  await expect(title).toHaveText(about);
}

/** Removes a site, whose page then gives way to the list. */
export async function removeSite(page: Page, name: string) {
  await openSite(page, name);
  await page.getByRole("button", { name: "Remove the site…" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: `Remove ${name}` })
    .click();
  await expect(page.getByRole("link", { name: "Add a site" })).toBeVisible();
}

/** What somebody enters for a new site. What is not here, the page works out. */
export interface NewSite {
  /** The name of a choice, such as "A shop" or "Ghost": files of one's own without one. */
  kind?: string;
  name?: string;
  /** Without one, that is decided later. */
  domain?: string;
  /** Also www., if not as the page has it. */
  www?: boolean;
  /** The version of PHP, or "" for plain pages without it. */
  php?: string;
  /** The app of the project that answers, by its label. */
  app?: string;
  title?: string;
  /** By its name, such as "Français". */
  language?: string;
}

/** Fills the page on which a site is added, and returns its form. The project's page is open. */
export async function newSite(page: Page, site: NewSite): Promise<Locator> {
  await openSection(page, "Sites");
  await page.getByRole("link", { name: "Add a site" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Add a site");
  const form = page.getByRole("form", { name: "New site" });
  await form
    .locator("label")
    .filter({
      has: page.getByRole("radio", { name: site.kind ?? "Files of my own", exact: true }),
    })
    .click();
  if (site.app) {
    await form.getByLabel("Which one answers").selectOption({ label: site.app });
  }
  const elsewhere = form.getByRole("button", { name: "Use a domain that I have elsewhere" });
  if (site.domain) {
    if (await elsewhere.isVisible()) await elsewhere.click();
    await form.getByLabel("Your domain").fill(site.domain);
    await expect(form.getByText("We look…")).toHaveCount(0);
    await expect(form.getByRole("status")).not.toBeEmpty();
  } else {
    await form.getByRole("button", { name: "Decide later" }).click();
  }
  await form.getByRole("button", { name: /^More/ }).click();
  if (site.php !== undefined) {
    await form
      .getByLabel("PHP version")
      .selectOption(site.php === "" ? { label: "Plain pages, without PHP" } : site.php);
  }
  if (site.name) await form.getByLabel("Site name").fill(site.name);
  if (site.title) await form.getByLabel("Title", { exact: true }).fill(site.title);
  if (site.language) await form.getByLabel("Language").selectOption({ label: site.language });
  if (site.www !== undefined) {
    await form.getByRole("checkbox", { name: /^Also www\./ }).setChecked(site.www);
  }
  return form;
}

/** Makes a site. Its own page is open then, and shows how that goes. */
export async function addSite(page: Page, site: NewSite) {
  const form = await newSite(page, site);
  await form.locator('button[type="submit"]').click();
  await expect(page).toHaveURL(/\/sites\/[a-z0-9-]+$/, { timeout: 30_000 });
}

/**
 * Adds a mailbox in the small window, and returns the password that is shown once: "" for one that is chosen here.
 * The page with a project's email is open.
 */
export async function addMailbox(
  page: Page,
  name: string,
  about: { domain?: string; size?: string; password?: string } = {},
): Promise<string> {
  await page.getByRole("button", { name: "Add a mailbox" }).click();
  const window = page.getByRole("dialog");
  await window.getByLabel("Its address").fill(name);
  if (about.domain) await window.getByLabel("Domain").selectOption({ label: `@${about.domain}` });
  if (about.size || about.password) {
    await window.getByRole("button", { name: "More" }).click();
    if (about.size) await window.getByLabel("Size (GiB)").fill(about.size);
    if (about.password) {
      await window.getByRole("checkbox", { name: "Type a password of your own" }).check();
      await window.getByLabel("Password", { exact: true }).fill(about.password);
    }
  }
  await window.getByRole("button", { name: "Add it" }).click();
  await expect(window.getByRole("heading", { level: 2 })).toHaveText(
    new RegExp(`^${name}@.* is there$`),
    { timeout: 30_000 },
  );
  const password = about.password
    ? ""
    : ((await window.getByRole("status", { name: "Its password" }).textContent()) ?? "");
  await window.getByRole("button", { name: "Done" }).click();
  await expect(window).toHaveCount(0);
  return password;
}

/** Adds a database in the small window, and returns the password of its user, which is shown once. */
export async function addDatabase(
  page: Page,
  kind: "MariaDB" | "PostgreSQL",
  name: string,
  user: string,
): Promise<string> {
  await page.getByRole("button", { name: "Add a database" }).click();
  const window = page.getByRole("dialog");
  await window.getByLabel("What is it for?").fill(name);
  await window
    .locator("label")
    .filter({ has: page.getByRole("radio", { name: kind, exact: true }) })
    .click();
  await window.getByRole("button", { name: "Add it" }).click();
  const password = window.getByRole("status", { name: "Its password" });
  await expect(password).toHaveText(/^[A-Za-z0-9]{24}$/, { timeout: 30_000 });
  const asks = window.getByLabel("What an app asks for");
  await expect(asks.locator("div").filter({ hasText: /^User/ })).toContainText(user);
  const shown = (await password.textContent()) ?? "";
  await window.getByRole("button", { name: "Done" }).click();
  await expect(window).toHaveCount(0);
  return shown;
}

/**
 * Leads a domain here that somebody has elsewhere, in the small window, and opens its page. The page with a
 * project's domains is open.
 */
export async function leadDomain(page: Page, domain: string) {
  await page.getByRole("button", { name: "Add a domain" }).click();
  const window = page.getByRole("dialog");
  await window.getByLabel("Which one?").fill(domain);
  // It looks for what there is in its DNS first.
  await window.getByRole("button", { name: /Yes: lead it here/ }).click({ timeout: 60_000 });
  await expect(window.getByRole("heading", { name: `${domain} is here` })).toBeVisible({
    timeout: 30_000,
  });
  await window.getByRole("link", { name: "Look through its records" }).click();
  await expect(window).toHaveCount(0);
  await expect(page.getByRole("heading", { name: domain, exact: true, level: 1 })).toBeVisible();
}

/** Opens the page about a domain, from the list of the open project's domains. */
export async function openDomain(page: Page, domain: string) {
  await page
    .getByRole("list", { name: "Domains", exact: true })
    .getByRole("link", { name: domain, exact: true })
    .click();
  await expect(page.getByRole("heading", { name: domain, exact: true, level: 1 })).toBeVisible();
}

/** What is under the open domain, with its records as other providers show them. */
export async function recordsOf(page: Page): Promise<Locator> {
  const under = card(page, "What is under it");
  await under.getByText("As records", { exact: true }).click();
  await expect(under.getByRole("radio", { name: "As records" })).toBeChecked();
  return under;
}

/** Opens the page about the mail of a domain. The page with the project's email is open. */
export async function openMailOf(page: Page, domain: string) {
  await page
    .getByRole("link", { name: "All about it", exact: true })
    .or(page.getByRole("link", { name: domain, exact: true }))
    .first()
    .click();
  await expect(page.getByRole("heading", { name: domain, exact: true, level: 1 })).toBeVisible();
}

/** Opens a mailbox at the side of the list, from the page with the project's email. */
export async function openMailbox(page: Page, address: string): Promise<Locator> {
  await page
    .getByRole("list", { name: /^Email under / })
    .getByRole("link", { name: address, exact: true })
    .click();
  const side = page.getByRole("dialog", { name: address, exact: true });
  await expect(side).toBeVisible();
  return side;
}

/** Closes what is open at the side, or in a window. */
export async function closeSide(page: Page) {
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
}

/** Opens the folder of all files of the open project, and returns the file manager. */
export async function allFiles(page: Page): Promise<Locator> {
  await openSection(page, "Files");
  const files = page.getByRole("region", { name: "File manager" });
  // It begins with the folder of a site, if there is one.
  await expect(files.getByRole("navigation", { name: "Folder" })).toBeVisible({ timeout: 60_000 });
  const all = files
    .getByRole("navigation", { name: "Places" })
    .getByRole("button", { name: "All files" });
  if (await all.isVisible()) await all.click();
  await expect(files.getByRole("table", { name: "Files in the home" })).toBeVisible({
    timeout: 60_000,
  });
  return files;
}

/** Opens the other ways to the files of the open project: a program, a key, and the command line. */
export async function otherWays(page: Page) {
  await openSection(page, "Files");
  await page.getByRole("link", { name: "Other ways in", exact: true }).click();
  await expect(page.getByRole("heading", { name: "With a key (SSH and SFTP)" })).toBeVisible();
}

/** All backups of the open project, and how each went: the page of the backups is open. */
export async function allBackups(page: Page): Promise<Locator> {
  const list = page.getByRole("list", { name: "Backups", exact: true });
  await expect(async () => {
    if (!(await list.isVisible())) {
      await page
        .getByRole("button", { name: /^All backups, and how each went/ })
        .click({ timeout: 5_000 });
    }
    await expect(list).toBeVisible({ timeout: 2_000 });
  }).toPass({ timeout: 60_000 });
  return list.locator(":scope > li");
}

/** Waits until the server has the domain whose page is open: its DNS, or its mail. */
export async function serverHas(page: Page, domain: string, timeout: number) {
  const head = page
    .getByRole("heading", { name: domain, exact: true, level: 1 })
    .locator("..")
    .getByText(/^(Applying|Failed|Name server failed)$/);
  await expect(head).toHaveCount(0, { timeout });
}

/** Waits until a site is made, on the page that shows it, and returns its address. */
export async function siteIsUp(page: Page, timeout: number): Promise<string> {
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(/ is up$/, { timeout });
  const look = page.getByRole("link", { name: "Look at it", exact: true });
  return (await look.getAttribute("href")) ?? "";
}

/** Opens the page about what the open project may use, and what it does. */
export async function openPlan(page: Page) {
  await openSection(page, "Overview");
  await page.getByRole("link", { name: "All about your plan and its use" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Plan and use");
}

/** The open project's name and its user on the server. */
export async function userOf(page: Page): Promise<{ project: string; uid: string }> {
  await openPlan(page);
  const text = (await page.getByText(/ \(UID \d+\)/).textContent()) ?? "";
  const [, project = "none", uid = "0"] = /(\S+) \(UID (\d+)\)/.exec(text) ?? [];
  return { project, uid };
}

/** Opens "Find or do" with its keys, and types something. */
export async function find(page: Page, words: string): Promise<Locator> {
  const field = page.getByRole("combobox", { name: "What do you want to find or do?" });
  await expect(page.getByRole("button", { name: "Find or do" })).toBeVisible();
  await page.keyboard.press("Control+k");
  await expect(field).toBeFocused();
  await field.fill(words);
  return page.getByRole("option");
}

/** A card of a page, by its title. */
export function card(page: Page, title: string): Locator {
  return page
    .locator("section")
    .filter({ has: page.getByRole("heading", { name: title, exact: true, level: 2 }) });
}

/** An entry of a list, by a text in it. */
export function entry(page: Page, list: string, name: string): Locator {
  return page
    .getByRole("list", { name: list, exact: true })
    .locator(":scope > li")
    .filter({ has: page.getByText(name, { exact: true }) });
}

/** Pastes text where the cursor is, as an editor takes it. */
export async function paste(page: Page, text: string) {
  await page.evaluate((t) => {
    const clipboardData = new DataTransfer();
    clipboardData.setData("text/plain", t);
    document.activeElement?.dispatchEvent(
      new ClipboardEvent("paste", { clipboardData, bubbles: true, cancelable: true }),
    );
  }, text);
}

/** Writes a question to the host, up to its button for sending it. */
export async function asksHost(page: Page, subject: string, text: string) {
  await page.goto("/panel/help");
  const form = page.getByRole("form", { name: "Ask for help" });
  await form.getByLabel("What is it about?").fill(subject);
  await form.getByRole("button", { name: /^Ask / }).click();
  await form.getByLabel("What happened").fill(text);
}

/** Something that runs in the open project besides its websites, in the list, by its name. */
export function runs(page: Page, name: string): Locator {
  return page
    .getByRole("list", { name: "What runs" })
    .getByRole("listitem")
    .filter({ has: page.getByRole("button", { name, exact: true }) });
}

/** Opens one of them at the side, if it is not. */
export async function openRunning(page: Page, name: string): Promise<Locator> {
  const side = page.getByRole("dialog", { name, exact: true });
  if (!(await side.isVisible())) {
    await runs(page, name).getByRole("button", { name, exact: true }).click();
  }
  await expect(side).toBeVisible();
  return side;
}

/** Begins to add an app, and returns the form for one of one's own, or for one with a Compose file. */
export async function addsApp(page: Page, way: "own" | "compose"): Promise<Locator> {
  await page.getByRole("button", { name: "Add an app" }).click();
  const side = page.getByRole("dialog", { name: "Add an app" });
  await side
    .getByRole("button", { name: way === "own" ? /^Your own app/ : /^One with a Compose file/ })
    .click();
  return side.getByRole("form", { name: way === "own" ? "Your own app" : "New container app" });
}
