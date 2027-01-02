// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Page, test } from "@playwright/test";
import { expectAccessible } from "../lib/accessible.ts";
import { visit } from "../lib/show.ts";

/** What a customer has, and what one does with one of it: mailboxes, domains, bills, apps and more (ADR-0082). */
const project = "/panel/projects/annas-tulips";
const at = (page: Page) => decodeURIComponent(new URL(page.url()).pathname).slice(project.length);
const hello = "hello@annas-tulips.example";
const domain = "annas-tulips.example";

test("a mailbox opens beside the list, and the keyboard goes in and out of it", async ({
  page,
}) => {
  await visit(page, `${project}/email`, "anna");
  const link = page.getByRole("link", { name: hello, exact: true });
  await link.focus();
  await page.keyboard.press("Enter");
  const side = page.getByRole("dialog", { name: hello });
  await expect(side).toBeVisible();
  // It has an address, which one can keep or send to somebody.
  expect(at(page)).toBe(`/email/${hello}`);
  await expect(side.getByRole("list", { name: `Passwords of ${hello}` })).toContainText(
    "Anna's iPhone",
  );
  await expectAccessible(page, "a mailbox at the side");
  await page.keyboard.press("Escape");
  await expect(side).toBeHidden();
  await expect(link).toBeFocused();
  expect(at(page)).toBe("/email");
  // The browser's own buttons do the same.
  await page.goBack();
  await expect(side).toBeVisible();
  await page.goBack();
  await expect(side).toBeHidden();
});

test("a domain in words, changed, and saved", async ({ page }) => {
  await visit(page, `${project}/domains`, "anna");
  await page.getByRole("link", { name: domain, exact: true }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(domain);
  await expect(page.getByRole("list", { name: "Mail", exact: true })).toContainText(
    "This server and Mailchimp",
  );
  const yours = page.getByRole("list", { name: "Yours" });
  await page.getByRole("button", { name: `Change till.${domain}` }).click();
  await page.getByLabel("IPv4 address").fill("203.0.113.90");
  await page.getByRole("dialog").getByRole("button", { name: "Change", exact: true }).click();
  await expect(yours).toContainText("Another server, 203.0.113.90");
  // Whoever goes on is asked first.
  await page.getByRole("link", { name: "Its mail" }).click();
  await page.getByRole("button", { name: "Stay here" }).click();
  await page.getByRole("region", { name: "Changes" }).getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("list", { name: "Changed lately" })).toContainText(
    `till.${domain} changed`,
  );
  await page.getByText("As records", { exact: true }).click();
  await expect(page.getByRole("table", { name: `Records of ${domain}` })).toContainText(
    "203.0.113.90",
  );
  await expectAccessible(page, "the records of a domain");
  await page.getByRole("link", { name: "Its mail" }).click();
  await expect(page.getByRole("link", { name: "Email", exact: true }).last()).toBeVisible();
  expect(at(page)).toBe(`/email/${domain}`);
});

test("an old address of a domain leads to its page", async ({ page }) => {
  await visit(page, `/panel/domains/annas-tulips/o-${domain}`, "anna");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(domain);
  expect(at(page)).toBe(`/domains/${domain}`);
  await page.getByRole("button", { name: "Move it away…" }).click();
  await expect(page.getByText("It is locked: nobody can move it away.")).toBeVisible();
  await expectAccessible(page, "how a domain moves away");
});

/** Goes into folders, one after the other. */
async function into(page: Page, ...folders: string[]) {
  for (const f of folders) {
    await page.getByRole("button", { name: `${f}, folder` }).click();
    await expect(
      page.getByRole("navigation", { name: "Folder" }).locator("[aria-current]"),
    ).toHaveText(f);
  }
}

test("a file at the side, changed, and found again by its name", async ({ page }) => {
  await visit(page, `${project}/files`, "anna");
  await into(page, "wp-content", "themes", "tulips");
  await page.getByRole("button", { name: "functions.php, file" }).click();
  const one = page.getByRole("region", { name: "functions.php" });
  await expect(one.locator("pre")).toContainText("The colours of the shop");
  await expectAccessible(page, "a file at the side");
  // What it is called is in no address.
  expect(page.url()).not.toContain("themes");
  expect(at(page)).toBe("/files");
  await one.getByRole("button", { name: "Edit" }).click();
  const text = page.getByRole("textbox", { name: "Contents of functions.php" });
  await text.click();
  await page.keyboard.press("Control+Home");
  await page.keyboard.type("<?php // changed\n");
  // Neither the browser's button nor a link loses it.
  await page.goBack();
  await page.getByRole("button", { name: "Stay here" }).click();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Saved", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Close" }).click();
  await expect(one.locator("pre")).toContainText("// changed");
  // Back leads through the folders.
  await page.getByRole("navigation", { name: "Places" }).getByText("journal").click();
  await expect(page.getByRole("table", { name: "Files in sites/journal/public" })).toBeVisible();
  await page.goBack();
  await expect(one).toBeVisible();
  await page.getByRole("button", { name: "All files" }).click();
  await page.getByRole("searchbox", { name: "Find a file in All files" }).fill("tulips.s");
  await page.getByRole("list", { name: "Found files" }).getByRole("button").click();
  const picture = page.getByRole("img", { name: "tulips.svg" });
  await expect
    .poll(() => picture.evaluate((i: HTMLImageElement) => i.naturalWidth))
    .toBeGreaterThan(0);
});

test("what one can have back of a day, and what would be lost", async ({ page }) => {
  await visit(page, `${project}/backups`, "anna");
  const days = page.getByRole("group", { name: "Which day" });
  await expect(days.getByRole("radio").first()).toBeChecked();
  const since = page.getByRole("list", { name: "What happened since then" });
  const before = await since.getByRole("listitem").count();
  // With the keyboard, from one day to the next.
  await days.getByRole("radio").first().focus();
  for (let i = 0; i < 4; i++) await page.keyboard.press("ArrowRight");
  await expect(days.getByRole("radio").nth(4)).toBeChecked();
  await expect.poll(() => since.getByRole("listitem").count()).toBeGreaterThan(before);
  await page.getByRole("button", { name: "Bring it back…: shop" }).click();
  await expect(page.getByRole("dialog", { name: /^Take shop back/ })).toBeVisible();
  await expectAccessible(page, "a site that is to come back");
  await page.keyboard.press("Escape");
  await page.getByRole("link", { name: "Which one…: mail" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Mail");
  await page.getByRole("checkbox", { name: /^hello@/ }).check();
  await page.getByRole("button", { name: "Put back" }).click();
  expect(at(page)).toBe("/backups");
});

test("lets a guest into one project, and takes it back", async ({ page }) => {
  await visit(page, "/panel/people", "anna");
  const people = page.getByRole("list", { name: "People" }).getByRole("listitem");
  await page.getByRole("button", { name: "Let somebody in" }).click();
  const window = page.getByRole("dialog", { name: "Let somebody in" });
  await expect(window.getByLabel("Their email address")).toBeFocused();
  await expectAccessible(page, "the window that lets somebody in");
  await page.keyboard.type("max@fotos.example");
  await window.getByRole("radio", { name: "The project annas-tulips, and nothing else" }).check();
  await window.getByRole("checkbox", { name: /^They only look/ }).check();
  await page.keyboard.press("Enter");
  await expect(window.getByText(/An email with a link goes to/)).toBeVisible();
  await window.getByRole("button", { name: "Done" }).click();
  await expect(people.filter({ hasText: "max@fotos.example" })).toBeVisible();

  const mira = people.filter({ hasText: "Mira Stein" });
  await expect(mira).toContainText("Only the project annas-tulips");
  await page.getByRole("button", { name: "Change Mira Stein in annas-tulips" }).click();
  await expectAccessible(page, "somebody at the side");
  await page.getByRole("radio", { name: "Only look" }).check();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Saved.")).toBeVisible();
  await page.getByRole("button", { name: /^Take all of it back/ }).click();
  await page.getByRole("button", { name: "Remove Mira Stein" }).click();
  await expect(mira).toHaveCount(0);
});

test("files that look harmful are set aside, and what closes the hole stays", async ({ page }) => {
  await visit(page, "/panel/projects/harbour-books/security", "tom");
  const lamp = page.getByRole("region", { name: "Needs you" });
  await expect(lamp.getByRole("listitem")).toHaveCount(2);
  await page.getByRole("button", { name: /^More: A file is not/ }).click();
  const side = page.getByRole("dialog");
  await expectAccessible(page, "a file that somebody changed");
  await side.getByRole("button", { name: /^It belongs here/ }).click();
  await expect(side).toBeHidden();
  await lamp.getByRole("button", { name: "Set both aside" }).click();
  await expect(lamp).toBeHidden();
  await expect(page.getByRole("heading", { name: "What to do then" })).toBeVisible();
  await page.getByRole("button", { name: /^Files that are set aside/ }).click();
  await expect(
    page.getByRole("list", { name: "Files of harbour-books set aside" }).getByRole("listitem"),
  ).toHaveCount(2);
  await expectAccessible(page, "files that are set aside");
});

test("the bills of a year, one of them, and what they say", async ({ page }) => {
  await visit(page, "/panel/bills", "anna");
  const years = page.getByRole("group", { name: "Year" });
  await years.locator("label").nth(1).click();
  const bills = page.getByRole("list", { name: /^Bills of / }).getByRole("listitem");
  // Once a year, her domain is on one of them.
  const domains = bills.filter({ hasText: "the domain annas-tulips.example" });
  await domains.getByRole("link").first().click();
  await expect(page.getByText("Paid", { exact: true })).toBeVisible();
  await expect(page.getByRole("table")).toContainText("The domain annas-tulips.example");
  await page.getByRole("main").getByRole("link", { name: "Bills" }).click();
  await page.getByRole("button", { name: "Change…" }).click();
  const side = page.getByRole("dialog", { name: "What your bills say" });
  await expect(side.getByLabel("Legal name of the firm")).toHaveValue("Annas Tulips");
  await expectAccessible(page, "what the bills say");
  await page.keyboard.press("Escape");
  await expect(side).toBeHidden();
});

test("a late bill says what follows, and is paid from there", async ({ page }) => {
  await visit(page, "/panel/bills", "tom");
  const lamp = page.getByRole("region", { name: /^Needs you: bill / });
  await expect(lamp.getByRole("definition")).toHaveCount(3);
  await expect(lamp).toContainText("harbour-books stands still");
  await lamp.getByRole("link", { name: /^Pay it now/ }).click();
  await expect(page.getByText("Late", { exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Pay in another way" })).toBeVisible();
});

test("a domain is ended, and goes on after all", async ({ page }) => {
  await visit(page, "/panel/products", "anna");
  const name = "annas-tulpen.example";
  const all = page.getByRole("list", { name: "What you have besides" });
  await all.getByRole("button", { name: `End it…: ${name}` }).click();
  const side = page.getByRole("dialog", { name });
  await side.getByRole("button", { name: /^End it on / }).click();
  await expect(side.getByRole("form", { name: /^Why you end / })).toBeVisible();
  await expectAccessible(page, "something that ends");
  await page.keyboard.press("Escape");
  await expect(all).toContainText("Ends on ");
  await all.getByRole("button", { name: `It ends…: ${name}` }).click();
  await side.getByRole("button", { name: `Let it go on: ${name}` }).click();
  await page.keyboard.press("Escape");
  await expect(all).not.toContainText("Ends on ");
});

test("a page answers it while one types, and if not, one asks with the same words", async ({
  page,
}) => {
  await visit(page, "/panel/help", "anna");
  const about = page.getByLabel("What is it about?");
  await about.fill("mail on my phone");
  const pages = page.getByRole("region", { name: "This may answer it" }).getByRole("link");
  await expect(pages.first()).toHaveText(/^Mail on a phone/);
  await expectAccessible(page, "pages that may answer it");
  await about.press("Enter");
  await expect(page.getByLabel("What happened")).toBeFocused();
  await page.keyboard.type("It rings, and nothing is there.");
  await page.getByRole("button", { name: "Send" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("mail on my phone");
  const said = page.getByRole("list", { name: "What was written" }).getByRole("listitem");
  await expect(said).toHaveText(/You, .*It rings, and nothing is there\./);
});

test("an answer leads to what it names, and one says whether it helped", async ({ page }) => {
  await visit(page, "/panel/help", "anna");
  await page.getByRole("link", { name: "How do I add somebody from my shop?" }).click();
  await page.getByRole("button", { name: "It is solved" }).click();
  const helped = page.getByRole("form", { name: "Did that help?" });
  await helped.getByText("Yes", { exact: true }).click();
  await helped.getByRole("button", { name: "Say so" }).click();
  const named = page.getByRole("list", { name: "From the answer" });
  await named.getByRole("link", { name: "Let somebody in" }).click();
  await expect(page.getByRole("dialog", { name: "Let somebody in" })).toBeVisible();
});

test("what does not run says why, and one is stopped and started", async ({ page }) => {
  const studio = "/panel/projects/studio-kern";
  await visit(page, `${studio}/apps`, "sofia");
  const all = page.getByRole("list", { name: "What runs" }).getByRole("listitem");
  // What has trouble comes first.
  await expect(all.first()).toContainText("Does not run");
  await all
    .first()
    .getByRole("button", { name: /^Read why/ })
    .click();
  await expect(page.getByRole("region", { name: /^Output of / })).toContainText("price_net");
  expect(new URL(page.url()).pathname).toBe(`${studio}/apps/import-of-prices`);
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "queue-of-the-shop", exact: true }).click();
  const side = page.getByRole("dialog", { name: "queue-of-the-shop" });
  await side.getByRole("button", { name: /^Stop/ }).click();
  await expect(side.getByText("Stopped", { exact: true })).toBeVisible();
  await expectAccessible(page, "a worker that is stopped");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Start: queue-of-the-shop" }).click();
  await expect(all.filter({ hasText: "queue-of-the-shop" })).toContainText("Runs");
});

test("an app of one's own is added from the list of ways", async ({ page }) => {
  await visit(page, "/panel/projects/studio-kern/apps", "sofia");
  await page.getByRole("button", { name: "Add an app" }).click();
  const side = page.getByRole("dialog", { name: "Add an app" });
  await expect(side.getByRole("link", { name: "Install Ghost" })).toBeVisible();
  await side.getByRole("button", { name: /^One with a Compose file/ }).click();
  await expect(side.getByRole("textbox", { name: "Compose file" })).toBeVisible();
  await expectAccessible(page, "the form with a Compose file");
  await side.getByRole("button", { name: /^Your own app/ }).click();
  await side.getByLabel("Name", { exact: true }).fill("tickets");
  await side.getByLabel("Command", { exact: true }).fill("node index.js");
  await expectAccessible(page, "the form for an app of one's own");
  await side.getByRole("button", { name: "Add it" }).click();
  await expect(side).toBeHidden();
  await expect(page.getByRole("button", { name: "tickets", exact: true })).toBeVisible();
});

test("a database says which site needs it, before anybody removes it", async ({ page }) => {
  await visit(page, `${project}/databases`, "anna");
  const all = page.getByRole("list", { name: "Databases" });
  await expect(all).toContainText("For the site shop");
  await all.getByRole("button", { name: "shop", exact: true }).click();
  const side = page.getByRole("dialog", { name: "shop" });
  await side.getByRole("button", { name: /^Remove it/ }).click();
  await expect(side.getByText("shop uses it, and stops working without it.")).toBeVisible();
  await expect(side.getByText(/from there, you can have it back/)).toBeVisible();
  await expect(side.getByRole("button", { name: "Remove this database" })).toBeDisabled();
  await expectAccessible(page, "a database that somebody wants to remove");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "reports", exact: true }).click();
  const user = page.getByRole("dialog", { name: "reports" });
  await expect(user.getByText("Only reads shop and journal")).toBeVisible();
});

test("another plan is a click away, and so is something more", async ({ page }) => {
  await visit(page, "/panel/products", "anna");
  await page.getByRole("button", { name: /^Take another plan: / }).click();
  const side = page.getByRole("dialog", { name: "Medium" });
  await side.getByRole("radio", { name: /^Large/ }).check();
  await expect(side.getByRole("button", { name: "Change to Large" })).toBeEnabled();
  await page.keyboard.press("Escape");
  await expect(side).toBeHidden();
  const more = page.getByRole("list", { name: "Something more" });
  await more.getByRole("link", { name: /^A second place/ }).click();
  await expect(page.getByRole("radio", { name: /^A second place/ })).toBeChecked();
});

test("a switch keeps others out of a site", async ({ page }) => {
  await visit(page, `${project}/security`, "anna");
  const attacks = page.getByRole("switch", { name: "Refuse attacks on journal" });
  await expect(attacks).not.toBeChecked();
  await attacks.focus();
  await page.keyboard.press("Space");
  await expect(attacks).toBeChecked();
  await expect(page.getByText("None in the last seven days")).toBeVisible();
});

test.describe("on a phone", () => {
  test.use({ viewport: { width: 360, height: 640 }, hasTouch: true, isMobile: true });

  test("a mailbox is a page of its own, and its end can be reached", async ({ page }) => {
    await visit(page, `${project}/email/${hello}`, "anna");
    const side = page.getByRole("dialog", { name: hello });
    await expect(side).toBeVisible();
    const box = await side.boundingBox();
    expect([box?.x, box?.width]).toEqual([0, 360]);
    const last = side.getByRole("button", { name: "Remove this mailbox…" });
    await last.scrollIntoViewIfNeeded();
    await expect(last).toBeInViewport();
    await side.getByRole("button", { name: "Close" }).click();
    await expect(side).toBeHidden();
    await expect(page.getByRole("link", { name: hello, exact: true })).toBeVisible();
  });

  test("nothing of a domain is wider than the screen", async ({ page }) => {
    await visit(page, `${project}/domains/${domain}`, "anna");
    for (const view of ["In words", "As records"]) {
      await page.getByText(view, { exact: true }).click();
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth - innerWidth),
        view,
      ).toBe(0);
    }
  });
});

test("a window does not stay over the page to which it leads", async ({ page }) => {
  await visit(page, "/panel/projects/annas-tulips/apps", "anna");
  await page.getByRole("button", { name: "Add an app" }).click();
  await page.getByRole("dialog").getByRole("link", { name: "Install Umami" }).click();
  await expect(page.getByRole("radio", { name: "Umami" })).toBeChecked();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  // The page before is as it was, and has no window open.
  await page.goBack();
  await expect(page.getByRole("button", { name: "Add an app" })).toBeVisible();
  await expect(page.getByRole("dialog")).toHaveCount(0);

  // Nor does it if one goes back with the browser while it is open.
  await page.getByRole("link", { name: "Email", exact: true }).click();
  await page.getByRole("button", { name: "Add a mailbox" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.goBack();
  await expect(page.getByRole("dialog")).toHaveCount(0);
});
