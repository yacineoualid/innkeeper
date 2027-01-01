// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Page, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { visit } from "../lib/show.ts";

/** Adding a site (ADR-0081), in a browser: the show house makes it a step at a time. */
const heading = (page: Page) => page.getByRole("heading", { level: 1 });
const name = (page: Page) => page.getByRole("textbox", { name: "Its name" });
const online = (page: Page) => page.getByRole("button", { name: "Put it online" });
const tulips = "/panel/projects/annas-tulips/new-site";

test("two questions, and one sees it being made until the light is on", async ({ page }) => {
  await visit(page, tulips, "anna");
  await expect(page.getByText(/itself has your shop already/)).toBeVisible();
  await name(page).fill("events");
  await expect(page.getByText("events.annas-tulips.example is free.")).toBeVisible();
  await page.getByRole("button", { name: /^More/ }).click();
  await expect(page.getByLabel("Title")).toHaveValue("Events");
  await expectAccessible(page, "the two questions");
  await online(page).click();
  await expect(heading(page)).toHaveText("Events is being made");
  await expectAccessible(page, "a site that is being made");
  // Whoever loads the page again sees the same.
  await expect(heading(page)).toHaveText("Events is up", { timeout: 20_000 });
  await expect(page.getByRole("img", { name: "A door, and its light is on" })).toBeVisible();
  await expectAccessible(page, "the lit door");
  // From there on it is a site like others.
  await page.getByRole("link", { name: /^All about it/ }).click();
  await expect(heading(page)).toHaveText("events");
});

test("what somebody typed is there still after a look elsewhere", async ({ page }) => {
  await visit(page, `${tulips}/shop`, "anna");
  await name(page).fill("bulbs");
  await page.getByRole("link", { name: "Email", exact: true }).click();
  await expect(heading(page)).toHaveText("Email");
  await page.goBack();
  await expect(name(page)).toHaveValue("bulbs");
  await expect(page.getByRole("radio", { name: "A shop" })).toBeChecked();
});

test("a domain from elsewhere waits for the one thing that only its owner can do", async ({
  page,
}) => {
  await visit(page, tulips, "anna");
  await page.getByRole("button", { name: "Use a domain that I have elsewhere" }).click();
  await page.getByLabel("Your domain").fill("https://tulip-fair.example/");
  await expect(page.getByText(/^It leads to another place today/)).toBeVisible();
  await online(page).click();
  await expect(heading(page)).toHaveText("Tulip Fair is ready", { timeout: 20_000 });
  const lamp = page.getByRole("region", { name: "Needs you" });
  await expect(lamp).toContainText("www.tulip-fair.example");
  await expectAccessible(page, "a domain that has to be led here");
});

test("a ZIP file is unpacked, and its first page found", async ({ page }) => {
  await visit(page, `${tulips}/files`, "anna");
  await name(page).fill("diary");
  await page.getByRole("button", { name: "Make its place" }).click();
  await expect(heading(page)).toHaveText("Now your files", { timeout: 20_000 });
  await expectAccessible(page, "a place for files");
  await page.getByLabel("A ZIP file with your site").setInputFiles({
    name: "site.zip",
    mimeType: "application/zip",
    buffer: Buffer.from("made up"),
  });
  await expect(page.getByRole("progressbar", { name: "Unpacking" })).toBeVisible();
  await expect(heading(page)).toHaveText("Diary is up", { timeout: 20_000 });
  await expect(page.getByText("Visitors get index.html first.")).toBeVisible();
});

test("files that somebody drops are packed by the browser", async ({ page }) => {
  await visit(page, `${tulips}/files`, "anna");
  await name(page).fill("diary");
  await page.getByRole("button", { name: "Make its place" }).click();
  await expect(heading(page)).toHaveText("Now your files", { timeout: 20_000 });
  // As the browser hands it out when somebody lets files go above the page.
  const dropped = await page.evaluateHandle(() => {
    const data = new DataTransfer();
    data.items.add(new File(["<h1>Hi</h1>"], "index.html"));
    data.items.add(new File(["h1 {}"], "style.css"));
    return data;
  });
  await page
    .getByRole("region", { name: "Drop a folder or a ZIP file here" })
    .dispatchEvent("drop", { dataTransfer: dropped });
  await expect(heading(page)).toHaveText("Diary is up", { timeout: 20_000 });
});

test("a full plan says so first, and the next one is a click away", async ({ page }) => {
  await visit(page, "/panel/projects/praxis-dr-vogt/new-site", "miriam");
  await expect(page.getByText("Your plan has room for one site, and that is there.")).toBeVisible();
  await expect(page.getByRole("region", { name: "What comes next" })).toContainText("€12.00");
  await page.getByRole("button", { name: "Change to Medium" }).click();
  await expect(page.getByRole("radio", { name: "WordPress" })).toBeChecked();
});

test("on a phone, the button stays at the bottom", async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 780 });
  await visit(page, tulips, "anna");
  await expect(online(page)).toBeInViewport();
  await name(page).fill("events");
  await expect(online(page)).toBeInViewport();
  // Nothing is wider than the phone.
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(360);
  await expectAccessible(page, "the two questions on a phone");
});

test("find or do opens it with the name in it", async ({ page }) => {
  await visit(page, "/panel", "anna");
  await page.keyboard.press("Control+k");
  await page.keyboard.type("site winter");
  await page.keyboard.press("Enter");
  await expect(name(page)).toHaveValue("winter");
});
