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

/** Who does it, how, and how many pages opened by themselves once it was done. */
type Task = [Visitor, (page: Page) => Promise<unknown>, number?];

const tasks: Record<string, Task> = {
  "Put a new WordPress site online": [
    "anna",
    async (page) => {
      await link(page, "Add a site").click();
      await page.getByRole("textbox", { name: "Its name" }).fill("events");
      await button(page, "Put it online").click();
      await expect(page.getByRole("heading", { name: "Events is being made" })).toBeVisible();
    },
  ],
  "Add a mailbox": [
    "anna",
    async (page) => {
      await link(page, "Email").click();
      await button(page, "Add a mailbox").click();
      await page.getByLabel("Its address").fill("lea");
      await button(page, "Add it").click();
      await expect(page.getByRole("status", { name: "Its password" })).toBeVisible();
    },
  ],
  "Bring back yesterday's version of a site": [
    "anna",
    async (page) => {
      await link(page, "shop").click();
      await button(page, "Go back to an earlier day").click();
      const dialog = page.getByRole("dialog", { name: "Take shop back to an earlier day?" });
      await expect(dialog.getByRole("checkbox", { name: "shop" })).toBeChecked();
      await dialog.getByLabel("To how it was").selectOption({ index: 1 });
      await dialog.getByRole("button", { name: "Go back" }).click();
      await expect(dialog).toBeHidden();
    },
  ],
  "Pay with another card": [
    "anna",
    async (page) => {
      await link(page, "Bills").click();
      await button(page, "Give another card").click();
      await page.waitForURL(/stripe\.example/);
    },
  ],
  "Go to the editor of a site": [
    "anna",
    async (page) => {
      const opens = page.waitForEvent("popup");
      await button(page, "Edit in WordPress: shop").click();
      await opens;
    },
  ],
  "Ask for help": [
    "anna",
    async (page) => {
      await link(page, "Help").click();
      const form = page.getByRole("form", { name: "Ask for help" });
      await form.getByLabel("What is it about?").fill("A page is slow");
      await form.getByRole("button", { name: /^Ask / }).click();
      await form.getByLabel("What happened").fill("It takes ten seconds.");
      await form.getByRole("button", { name: "Send" }).click();
      await expect(form).toBeHidden();
    },
  ],
  "Answer whoever waits longest": [
    "jonas",
    async (page) => {
      await link(page, /^Tickets/).click();
      // Whoever waits longest is open at once.
      await page.getByLabel("To Luca Conti").fill("It is up again.");
      await page.getByRole("button", { name: "Send", exact: true }).click();
      await expect(
        page.getByText("Your answer to “My shop shows an error” is sent."),
      ).toBeVisible();
      await expect(
        page.getByRole("heading", { name: "Mail does not reach one customer" }),
      ).toBeVisible();
      // One less waits, and the menu knows it at once.
      await expect(
        page.getByRole("link", { name: "Tickets", exact: true }),
      ).toHaveAccessibleDescription("2 waiting");
    },
    // The next one that waits. Whoever has answered one has not gone there for this one.
    1,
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
      await page.getByRole("link", { name: "New customer", exact: true }).click();
      const fresh = page.getByRole("dialog", { name: "New customer" });
      await fresh.getByLabel("Name", { exact: true }).fill("Moss and Fern");
      await fresh.getByLabel("Owner's email address").fill("ada@moss-and-fern.example");
      await fresh.getByText("With a project, Small").click();
      await expect(fresh.getByLabel("The project's name")).toHaveValue("mossandfern");
      await button(page, "Add customer").click();
      await expect(page.getByRole("dialog", { name: "Moss and Fern is here" })).toBeVisible();
    },
  ],
};

for (const [name, [as, does, opened = 0]] of Object.entries(tasks)) {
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
      pages: effort.pages - start.pages - opened,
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
