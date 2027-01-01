// SPDX-License-Identifier: AGPL-3.0-only

import { expect, type Page } from "@playwright/test";

/** The list of the support desk, in which the first one that waits is open at once. */
export const ticketList = (page: Page) => page.getByRole("list", { name: "Tickets", exact: true });

/** Opens one of the tickets from the list, and waits until it is there. */
export async function openTicket(page: Page, subject: string) {
  await page.goto("/console/support");
  await ticketList(page).getByRole("link", { name: subject }).click();
  await expect(
    page
      .getByRole("region", { name: "The conversation" })
      .getByRole("heading", { name: subject, level: 2 }),
  ).toBeVisible();
}

/** Sends an answer in the open ticket. The next one that waits opens then, and this goes back to where it was. */
export async function answerTicket(page: Page, text: string, { close = false } = {}) {
  const ticket = page.url();
  await page.getByLabel(/^To /).fill(text);
  await page
    .getByRole("button", { name: close ? "Send, and close it" : "Send", exact: true })
    .click();
  await expect(page.getByText(/^(It is sent\.|Your answer to “)/)).toBeVisible();
  await page.goto(ticket);
  await expect(page.getByRole("list", { name: "What was written" })).toContainText(text);
}

/** Opens what is rarely done with a ticket, such as putting it into another one. */
export async function moreOfTicket(page: Page) {
  await page.getByRole("button", { name: "More about this ticket" }).click();
  await expect(page.getByRole("dialog", { name: "This ticket" })).toBeVisible();
}
