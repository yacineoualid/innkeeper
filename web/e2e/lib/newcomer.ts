// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Page } from "@playwright/test";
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

/** Answers the wizard as a newcomer does. */
export async function wizard(page: Page, purpose = "My own apps and sites") {
  const title = page.locator("#setup-step-title");
  for (let i = 0; i < 10; i++) {
    await title.waitFor();
    const step = (await title.textContent()) ?? "";
    if (step === "Review and finish") break;
    if (step === "Purpose") await page.getByText(purpose).click();
    if (step === "Hosting model") await page.getByText("Manage only this server").click();
    if (step === "Server identity") {
      const address = page.getByLabel("Public IPv4 address");
      if ((await address.inputValue()) === "") await address.fill(settings.publicIPv4);
    }
    if (step === "Backups") {
      await page.getByRole("radio", { name: "A directory on this server" }).check();
      await page.getByLabel("Directory", { exact: true }).fill("/var/backups/innkeeper");
    }
    await page.getByRole("button", { name: "Save and continue" }).click();
    await expect(title).not.toHaveText(step);
  }
  await page.getByRole("button", { name: "Finish setup" }).click();
  await expect(page.getByRole("heading", { name: "Setup is finished" })).toBeVisible();
}
