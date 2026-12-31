// SPDX-License-Identifier: AGPL-3.0-only

import { readFileSync } from "node:fs";
import { expect, type Page, test } from "@playwright/test";
import { countOn, type Effort } from "../lib/count.ts";
import { type Visitor, visit } from "../lib/show.ts";

/**
 * Ten things that people do often, each from the first page on, as somebody does them who knows the
 * way. tasks.json has what each took before the new interface (docs/ui-plan.md, slice 1). None may
 * take more. Whoever makes one shorter leaves these numbers as they are: they are the beginning.
 */
const before: Record<string, Effort> = JSON.parse(
  readFileSync(new URL("tasks.json", import.meta.url), "utf8"),
);

const button = (page: Page, name: string | RegExp) => page.getByRole("button", { name });
const link = (page: Page, name: string | RegExp) => page.getByRole("link", { name });

const tasks: Record<string, [Visitor, (page: Page) => Promise<unknown>]> = {
  "Put a new WordPress site online": [
    "anna",
    async (page) => {
      await link(page, "Apps and databases").click();
      await button(page, "Install WordPress").click();
      const form = page.getByRole("form", { name: "Install WordPress" });
      await form.getByLabel("Name", { exact: true }).fill("events");
      await form.getByLabel("Domain", { exact: true }).fill("events.annas-tulips.example");
      await form.getByLabel("Title").fill("Events");
      await form.getByRole("button", { name: "Install WordPress" }).click();
      await expect(form).toBeHidden();
    },
  ],
  "Add a mailbox": [
    "anna",
    async (page) => {
      await link(page, "Email").click();
      await button(page, "Open annas-tulips.example").click();
      await button(page, "Add a mailbox").click();
      await page.getByRole("form", { name: "New mailbox" }).getByLabel("Name").first().fill("lea");
      await button(page, "Create the mailbox").click();
      await expect(page.getByText("lea@annas-tulips.example").first()).toBeVisible();
    },
  ],
  "Bring back yesterday's version of a site": [
    "anna",
    async (page) => {
      await link(page, "Backups").click();
      await button(page, /^Look inside/)
        .nth(1)
        .click();
      const backup = page.getByRole("region", { name: "Backup" });
      await backup.getByRole("button", { name: /^sites/ }).click();
      await backup.getByRole("checkbox", { name: "Choose shop" }).check();
      await backup.getByRole("checkbox", { name: "shop", exact: true }).check();
      await backup.getByText("In place of what is there").click();
      await backup.getByRole("button", { name: "Put back" }).click();
      await page.getByRole("dialog").getByRole("button", { name: "Put back" }).click();
      await expect(page.getByRole("dialog")).toBeHidden();
    },
  ],
  "Pay with another card": [
    "anna",
    async (page) => {
      await link(page, "Bills").click();
      await button(page, "Choose another one…").click();
      await page.waitForURL(/stripe\.example/);
    },
  ],
  "Go to the editor of a site": [
    "anna",
    async (page) => {
      await link(page, "Sites").click();
      const opens = page.waitForEvent("popup");
      await button(page, /^Sign in as anna to shop/).click();
      await opens;
    },
  ],
  "Ask for help": [
    "anna",
    async (page) => {
      await link(page, "Help").click();
      await button(page, "Ask for help").click();
      const form = page.getByRole("form", { name: "Ask for help" });
      await form.getByLabel("In a few words").fill("A page is slow");
      await form.getByLabel("What happened").fill("It takes ten seconds.");
      await form.getByRole("button", { name: /^Ask|^Send/ }).click();
      await expect(form).toBeHidden();
    },
  ],
  "Answer whoever waits longest": [
    "jonas",
    async (page) => {
      await link(page, /^Tickets/).click();
      await link(page, "My shop shows an error").click();
      await page.getByLabel("To Luca Conti").fill("It is up again.");
      await page.getByRole("button", { name: "Send", exact: true }).click();
      const written = page.getByRole("list", { name: "What was written" });
      await expect(written).toContainText("It is up again.");
      // One less waits, and the menu knows it at once.
      await expect(
        page.getByRole("link", { name: "Tickets", exact: true }),
      ).toHaveAccessibleDescription("2 waiting");
    },
  ],
  "Accept an order that waits": [
    "jonas",
    async (page) => {
      await link(page, "Orders and shop").click();
      await button(page, "Accept the order B-2026-311").click();
      await expect(page.getByText(/B-2026-311 is accepted/)).toBeVisible();
    },
  ],
  "Find whose domain it is, and open their project": [
    "jonas",
    async (page) => {
      await link(page, "Domains").click();
      await page.getByLabel(/^Search|^Find/).fill("olive");
      await link(page, "olive-and-salt").first().click();
      await expect(page.getByRole("heading", { level: 1 })).toHaveText(/olive-and-salt/);
    },
  ],
  "Take in a new customer with a project": [
    "jonas",
    async (page) => {
      // "3 customers wait for an answer" is a link on the first page, too.
      await page.getByRole("link", { name: "Customers", exact: true }).click();
      await page.getByLabel("Name", { exact: true }).fill("Moss and Fern");
      await page.getByLabel("Owner's email address").fill("ada@moss-and-fern.example");
      await button(page, "Add customer").click();
      await link(page, "Moss and Fern").first().click();
      await page.getByLabel("New project").fill("mossandfern");
      await button(page, "Create project").click();
      await expect(page.getByRole("list", { name: "Projects" })).toContainText("mossandfern");
    },
  ],
};

for (const [name, [as, does]] of Object.entries(tasks)) {
  test(name, async ({ page }, info) => {
    await page.route(/stripe\.example|wp-login/, (r) => r.fulfill({ body: "elsewhere" }));
    const effort = await countOn(page);
    await visit(page, as === "anna" ? "/panel" : "/console", as);
    const start = { ...effort };
    await does(page);
    // What was counted last may still be on its way here.
    await page.waitForTimeout(100);
    const took: Effort = {
      clicks: effort.clicks - start.clicks,
      fields: effort.fields - start.fields,
      pages: effort.pages - start.pages,
    };
    const was = before[name];
    const say = (e: Effort) => `${e.clicks} clicks, ${e.fields} fields, ${e.pages} pages`;
    info.annotations.push({ type: "effort", description: say(took) });
    console.log(`${name}: ${say(took)}${was ? `, before: ${say(was)}` : ""}`);
    if (!was) throw new Error(`tasks.json has nothing about "${name}"`);
    expect(took.clicks, "clicks").toBeLessThanOrEqual(was.clicks);
    expect(took.fields, "fields").toBeLessThanOrEqual(was.fields);
    expect(took.pages, "pages").toBeLessThanOrEqual(was.pages);
  });
}

test("tasks.json names no other tasks", () => {
  expect(Object.keys(before).sort()).toEqual(Object.keys(tasks).sort());
});
