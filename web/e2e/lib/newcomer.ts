// SPDX-License-Identifier: AGPL-3.0-only

import { type Browser, expect, type Locator, type Page } from "@playwright/test";
import { addVirtualAuthenticator } from "./passkey.ts";
import { settings } from "./settings.ts";

/** Opens the setup link of a new server, and becomes its first administrator. */
export async function firstAdministrator(page: Page) {
  await page.goto(settings.setupURL);
  const next = page.getByRole("button", { name: "Continue", exact: true });
  await next.click();
  await next.click();
  await page.getByLabel("Your name").fill("Ada Example");
  await page.getByLabel("Email address").fill("ada@example.com");
  await page.getByRole("button", { name: "Create passkey and continue" }).click();
  await expect(page).toHaveURL(/\/console\/setup$/);
}

interface Answers {
  /** What the server is for, as the setup asks it. */
  use?: "My own sites and apps" | "The sites of my clients" | "A hosting business";
  /** Whoever sells is asked how many servers there will be. */
  servers?: "Only this one" | "Several, in time";
  hostName?: string;
  /** Those of this installation, which then has the DNS of its domains. */
  nameServers?: string;
  /** Who sells. Without it, that is left for later. */
  business?: { name: string; address: string; country: string; currency: string };
  /** Takes the emails. Without it, nobody is written to. */
  relay?: { host: string; port: string; sender: string; user: string; password: string };
  /** Where the backups go. Without it, to a directory on the server. */
  bucket?: { endpoint: string; name: string; keyId: string; key: string };
}

/** Waits for a question of the setup, which gets the focus once it is there. */
async function asked(page: Page, question: string) {
  await expect(page.getByRole("heading", { level: 1, name: question })).toBeVisible();
}

/** Answers the setup as a newcomer does, until the lights are on. */
export async function wizard(page: Page, answers: Answers = {}) {
  const goOn = page.getByRole("button", { name: "Go on", exact: true });
  const later = page.getByRole("button", { name: "Ask me later" });
  const use = answers.use ?? "My own sites and apps";
  const sells = use === "A hosting business";
  await asked(page, "What is this server for?");
  await page.getByText(use, { exact: true }).click();
  await goOn.click();
  if (sells) {
    await asked(page, "How many servers will there be?");
    await page.getByText(answers.servers ?? "Only this one", { exact: true }).click();
    await goOn.click();
  }

  await asked(page, "What is it called?");
  const address = page.getByLabel("Public IPv4 address");
  if ((await address.inputValue()) === "") await address.fill(settings.publicIPv4);
  if (answers.hostName) await page.getByLabel("Host name").fill(answers.hostName);
  if (answers.nameServers) {
    await page.getByRole("radio", { name: "This installation" }).check();
    await page.getByLabel("Name servers").fill(answers.nameServers);
  }
  await goOn.click();

  await asked(page, "How does it write to you?");
  if (answers.relay) {
    await page.getByLabel("Relay", { exact: true }).fill(answers.relay.host);
    await page.getByLabel("Port", { exact: true }).fill(answers.relay.port);
    await page.getByLabel("Emails are from").fill(answers.relay.sender);
    await page.getByLabel("User name").fill(answers.relay.user);
    await page.getByLabel("Password").fill(answers.relay.password);
    await goOn.click();
  } else {
    await later.click();
  }

  await asked(page, "Where do backups go?");
  if (answers.bucket) {
    await page.getByText("A bucket at another place", { exact: true }).click();
    await page.getByLabel("Endpoint").fill(answers.bucket.endpoint);
    await page.getByLabel("Bucket", { exact: true }).fill(answers.bucket.name);
    await page.getByLabel("Access key ID").fill(answers.bucket.keyId);
    await page.getByLabel("Secret key").fill(answers.bucket.key);
  } else {
    await page.getByText("A disk of this server", { exact: true }).click();
    await expect(page.getByLabel("Directory", { exact: true })).toHaveValue(
      "/var/backups/innkeeper",
    );
  }
  await page
    .getByRole("button", { name: sells ? "Try it, and go on" : "Try it, and finish" })
    .click();

  if (sells) {
    await expect(page.getByRole("heading", { level: 1, name: "Who sells?" })).toBeVisible({
      timeout: 60_000,
    });
    if (answers.business) {
      await page.getByLabel("Legal name").fill(answers.business.name);
      await page.getByLabel("Address", { exact: true }).fill(answers.business.address);
      await page.getByLabel("Country").fill(answers.business.country);
      await page.getByLabel("Currency").fill(answers.business.currency);
      await page.getByLabel("Tax regime").selectOption({ label: "EU VAT, with the One-Stop Shop" });
      await page.getByRole("button", { name: "Finish", exact: true }).click();
    } else {
      await later.click();
    }
  }
  await expect(page.getByRole("heading", { name: "The lights are on" })).toBeVisible({
    timeout: 60_000,
  });
}

/** Accepts an invitation in a browser of its own, with a new passkey. */
export async function accept(
  browser: Browser,
  link: string,
  who: { name: string; email: string },
  at = settings.baseURL,
): Promise<Page> {
  const context = await browser.newContext({ baseURL: at });
  const own = await context.newPage();
  await addVirtualAuthenticator(own);
  await own.goto(link);
  await expect(own.getByText(who.email)).toBeVisible();
  await own.getByLabel("Your name").fill(who.name);
  await own.getByRole("button", { name: /passkey/ }).click();
  // Whoever is not on the staff comes to the panel.
  await expect(own).toHaveURL(/\/panel(\/|$)/);
  return own;
}

/**
 * Does something that needs a passkey used in the last 10 minutes, and waits
 * for what comes of it. Whether the page asks for one depends on the time.
 */
export async function confirmed(on: Page, act: () => Promise<void>, done: Locator) {
  await act();
  const stepUp = on.getByRole("dialog", { name: "Confirm it is you" });
  await expect(async () => {
    if (await stepUp.isVisible()) await stepUp.getByRole("button", { name: "Use passkey" }).click();
    await expect(done).toBeVisible({ timeout: 2_000 });
  }).toPass({ timeout: 60_000 });
}
