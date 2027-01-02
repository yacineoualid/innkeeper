// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Page, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { visit } from "../lib/show.ts";

const asks = (page: Page, name: string) =>
  expect(page.getByRole("heading", { level: 1, name })).toBeFocused();

test("six questions, and the lights are on", async ({ page }) => {
  await visit(page, "/console/setup", "olga");
  await page.getByText("A hosting business").click();
  await page.getByRole("button", { name: "Go on" }).click();
  await asks(page, "How many servers will there be?");
  await page.getByText("Several, in time").click();
  await expectAccessible(page, "how many servers");
  await page.getByRole("button", { name: "Go on" }).click();
  await asks(page, "What is it called?");
  await page.getByText(/^What this server does, and/).click();
  await expect(page.getByLabel("Control plane")).toBeDisabled();
  await expectAccessible(page, "what it is called");
  await page.getByRole("button", { name: "Go on" }).click();
  await asks(page, "How does it write to you?");
  await page.getByText(/^When this server is off/).click();
  await page.getByRole("button", { name: "Run the checks" }).click();
  await expectAccessible(page, "emails");
  await page.getByRole("button", { name: "Ask me later" }).click();
  await asks(page, "Where do backups go?");
  await page.getByText("A bucket at another place").click();
  await page.getByLabel("Endpoint").fill("https://s3.lagerhaus.example");
  await page.getByLabel("Bucket", { exact: true }).fill("olga");
  await page.getByLabel("Access key ID").fill("AKOLGA");
  await page.getByLabel("Secret key").fill("not a real one");
  await expectAccessible(page, "where backups go");
  await page.getByRole("button", { name: "Try it, and go on" }).click();
  await asks(page, "Who sells?");
  await expectAccessible(page, "who sells");
  await page.getByRole("button", { name: "Ask me later" }).click();
  await asks(page, "The lights are on");
  await expect(page.getByRole("region", { name: "Left for later" })).toContainText(
    "Nobody knows who sells",
  );
  await expectAccessible(page, "the lights are on");
  await page.setViewportSize({ width: 360, height: 780 });
  await expectAccessible(page, "the lights are on, on a phone");
});

test("the setup on a phone, with a way back", async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 780 });
  await visit(page, "/console/setup", "olga");
  await page.getByText("My own sites and apps").click();
  await expect(page.getByText("Question 1 of 4")).toBeVisible();
  await page.getByRole("button", { name: "Go on" }).click();
  await asks(page, "What is it called?");
  await page.getByRole("button", { name: "Back" }).click();
  await asks(page, "What is this server for?");
  await expect(page.getByRole("radio", { name: "My own sites and apps" })).toBeChecked();
});
