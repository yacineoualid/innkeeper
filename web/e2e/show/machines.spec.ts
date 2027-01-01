// SPDX-License-Identifier: AGPL-3.0-only

import { expect, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { rule, serverLinks } from "../lib/servers.ts";
import { visit } from "../lib/show.ts";

/** Servers: the list, adding one, and what one of them does (ADR-0085). */

test("a server is added, and the window says when it is there", async ({ page }) => {
  await visit(page, "/console/servers", "jonas");
  await expect(page.getByText("All three are there. Two need a look.")).toBeVisible();
  await page.getByRole("button", { name: "Add a server" }).click();
  const window = page.getByRole("dialog", { name: "Add a server" });
  await window.getByRole("radio", { name: /^Choose each job/ }).check();
  await expectAccessible(page, "the window with each job");
  await window.getByRole("radio", { name: /^A second name server/ }).check();
  await window.getByRole("button", { name: "Show the command" }).click();
  await expect(window.getByLabel("Join command", { exact: true })).toHaveValue(
    /install\.sh --join ikjoin_/,
  );
  await expectAccessible(page, "the command for a new server");
  await window.getByRole("button", { name: "Close" }).first().click();
  await expect(page.getByRole("list", { name: "Servers that are awaited" })).toContainText(
    "Domain names.",
  );
  await page.getByRole("button", { name: /^Take it back/ }).click();
  await expect(page.getByRole("list", { name: "Servers that are awaited" })).toHaveCount(0);

  await page.getByRole("button", { name: "Add a server" }).click();
  await window.getByRole("button", { name: "Show the command" }).click();
  await expect(window.getByText("fra-3 is there")).toBeVisible({ timeout: 20_000 });
  await expectAccessible(page, "a server that has just come");
});

test("what a server does, in sentences", async ({ page }) => {
  await visit(page, "/console/servers", "jonas");
  await serverLinks(page).filter({ hasText: "fra-1" }).click();
  await page.getByRole("link", { name: "What it does" }).click();
  await rule(page, "Websites").getByRole("button", { name: "Certificates…" }).click();
  const list = page.getByRole("dialog", { name: "Certificates" });
  await expect(list.getByRole("cell", { name: "annas-tulips.example", exact: true })).toBeVisible();
  await expectAccessible(page, "the window with certificates");
  await page.keyboard.press("Escape");
  await rule(page, "Spam").getByRole("switch", { name: "Look for spam" }).click();
  await expect(rule(page, "Spam").getByText("Nobody looks for spam")).toBeVisible();
  await rule(page, "FTP").getByRole("switch").click();
  await expect(rule(page, "FTP").getByText(/^Programs connect to/)).toBeVisible();
  await rule(page, "Disk limits").getByRole("button", { name: "Change…" }).click();
  await expectAccessible(page, "the window about disk limits");
  await page.keyboard.press("Escape");
  await page.getByRole("link", { name: "Who gets in" }).click();
  await expect(page.getByRole("row", { name: /^Websites/ })).toContainText(
    "80, 443, and 443 for UDP",
  );
  await page.getByRole("button", { name: "Open another port…" }).click();
  await expectAccessible(page, "the window that opens a port");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Open an address…" }).click();
  await expectAccessible(page, "the window that opens an address");
  await page.keyboard.press("Escape");
  // What waits for it can be done where it is said.
  await page.getByRole("button", { name: "Restart it…" }).click();
  await expect(page.getByRole("dialog", { name: "Restart the server" })).toBeVisible();
  await expectAccessible(page, "the question before a restart");
});

test("another server is the one that was opened", async ({ page }) => {
  await visit(page, "/console/servers", "jonas");
  await serverLinks(page).filter({ hasText: "hel-1" }).click();
  await page.getByRole("link", { name: "What it does" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "hel-1" })).toBeVisible();
  await rule(page, "Take it out").getByRole("button", { name: "Take it out…" }).click();
  await expect(page.getByRole("dialog", { name: "Take out hel-1" })).toContainText(
    "47 projects are on it.",
  );
  await expectAccessible(page, "the question before a server is taken out");
});

test("advice, in the order of the AI, and put away", async ({ page }) => {
  await visit(page, "/console/advice", "jonas");
  await expect(
    page.getByText("Four things should be done soon. Two would be better."),
  ).toBeVisible();
  await expect(
    page.getByRole("list", { name: "What is as it should be" }).getByRole("listitem"),
  ).toHaveCount(9);
  await page.getByRole("button", { name: "Put it in order" }).click();
  const list = page.getByRole("list", { name: "Advice", exact: true });
  await expect(list.getByRole("heading").first()).toContainText("disk space · hel-1");
  await expectAccessible(page, "advice in the order of the AI");
  await page.getByRole("button", { name: /^Not for us… Some of the staff/ }).click();
  await expectAccessible(page, "the question before advice is put away");
  await page.getByLabel("Why (optional)").fill("She is away.");
  await page.getByRole("button", { name: "Put it away" }).click();
  await expect(page.getByRole("list", { name: "Put away" })).toContainText("She is away.");
});

test("who is shut out, and who never is", async ({ page }) => {
  await visit(page, "/console/guard", "jonas");
  await page.getByText("Those who were").click();
  await expectAccessible(page, "Guard with all that is over");
  await page.getByRole("button", { name: "Add one…" }).click();
  const window = page.getByRole("dialog", { name: "Never ban an address" });
  await expectAccessible(page, "the window for an address that is never shut out");
  await window.getByLabel("Address or network").fill("192.0.2.0/24");
  await window.getByLabel("Whose it is").fill("Mira at home");
  await window.getByRole("button", { name: "Never ban it" }).click();
  await expect(page.getByText("Two of yours are on your list")).toBeVisible();
  await page.getByRole("switch", { name: "Ban addresses that fail to sign in" }).click();
  await expect(page.getByText("Nobody is shut out while this is off.")).toBeVisible();
});

test("a newer version, and the log", async ({ page }) => {
  await visit(page, "/console/updates", "jonas");
  await page.getByRole("button", { name: "By command line instead" }).click();
  await expectAccessible(page, "the window with the commands for an update");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Install 0.4.0-alpha.2…" }).click();
  await expectAccessible(page, "the window before an update");
  await page.keyboard.press("Escape");
  await visit(page, "/console/audit", "jonas");
  await page.getByRole("button", { name: "Check the log" }).click();
  await expect(page.getByText("All 9,100 entries are as they were written.")).toBeVisible();
  await expectAccessible(page, "the log after a check");
  await visit(page, "/console/jobs", "jonas");
  await page.getByRole("group", { name: "Which jobs" }).getByText("Failing").click();
  await expect(page.getByRole("list", { name: "Jobs" }).locator(":scope > li")).toHaveCount(2);
  await expectAccessible(page, "the jobs that fail");
});
