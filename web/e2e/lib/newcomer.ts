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
  /** "Shared hosting" has customers. */
  model?: string;
  hostName?: string;
  /** Those of this installation, which then has the DNS of its domains. */
  nameServers?: string;
  /** Who sells, for a commercial hosting service. */
  business?: { name: string; address: string; country: string; currency: string };
  /** Takes the emails. Without it, nobody is written to. */
  relay?: { host: string; port: string; sender: string; user: string; password: string };
  /** Where the backups go. Without it, to a directory on the server. */
  bucket?: { endpoint: string; name: string; keyId: string; key: string };
}

/** Answers the wizard as a newcomer does. */
export async function wizard(page: Page, answers: Answers = {}) {
  const title = page.locator("#setup-step-title");
  for (let i = 0; i < 10; i++) {
    await title.waitFor();
    const step = (await title.textContent()) ?? "";
    if (step === "Review and finish") break;
    if (step === "Purpose") {
      const purpose = answers.business ? "A commercial hosting service" : "My own apps and sites";
      await page.getByText(purpose).click();
    }
    if (step === "Business" && answers.business) {
      await page.getByLabel("Legal name").fill(answers.business.name);
      await page.getByLabel("Address").fill(answers.business.address);
      await page.getByLabel("Country").fill(answers.business.country);
      await page.getByLabel("Currency").fill(answers.business.currency);
      await page.getByLabel("Tax regime").selectOption({ label: "EU VAT, with the One-Stop Shop" });
    }
    if (step === "Hosting model") {
      const model = answers.model ?? "Manage only this server";
      await page.getByText(model, { exact: true }).click();
    }
    if (step === "Server identity") {
      const address = page.getByLabel("Public IPv4 address");
      if ((await address.inputValue()) === "") await address.fill(settings.publicIPv4);
      if (answers.hostName) await page.getByLabel("Host name").fill(answers.hostName);
      if (answers.nameServers) {
        await page.getByRole("radio", { name: "This installation" }).check();
        await page.getByLabel("Name servers").fill(answers.nameServers);
      }
    }
    if (step === "Email" && answers.relay) {
      await page.getByLabel("Relay", { exact: true }).fill(answers.relay.host);
      await page.getByLabel("Port", { exact: true }).fill(answers.relay.port);
      await page.getByLabel("Emails are from").fill(answers.relay.sender);
      await page.getByLabel("User name").fill(answers.relay.user);
      await page.getByLabel("Password").fill(answers.relay.password);
    }
    if (step === "Backups" && answers.bucket) {
      await page.getByRole("radio", { name: "An S3-compatible bucket" }).check();
      await page.getByLabel("Endpoint").fill(answers.bucket.endpoint);
      await page.getByLabel("Bucket", { exact: true }).fill(answers.bucket.name);
      await page.getByLabel("Access key ID").fill(answers.bucket.keyId);
      await page.getByLabel("Secret key").fill(answers.bucket.key);
    } else if (step === "Backups") {
      await page.getByRole("radio", { name: "A directory on this server" }).check();
      await page.getByLabel("Directory", { exact: true }).fill("/var/backups/innkeeper");
    }
    await page.getByRole("button", { name: "Save and continue" }).click();
    await expect(title).not.toHaveText(step);
  }
  await page.getByRole("button", { name: "Finish setup" }).click();
  await expect(page.getByRole("heading", { name: "Setup is finished" })).toBeVisible();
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
