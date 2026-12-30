// SPDX-License-Identifier: AGPL-3.0-only

import { type Invoice, InvoiceKind, InvoiceState, LateStep, MovementKind } from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { formatDate } from "./format.ts";
import { moneyText } from "./money.ts";

/** What became of a bill, for people (ADR-0047). */
export const invoiceStates: { value: InvoiceState; label: string; tone: Tone }[] = [
  { value: InvoiceState.DRAFT, label: "Draft", tone: "neutral" },
  { value: InvoiceState.OPEN, label: "Open", tone: "info" },
  { value: InvoiceState.OVERDUE, label: "Overdue", tone: "danger" },
  { value: InvoiceState.SETTLED, label: "Settled", tone: "success" },
];

const moving: { label: string; tone: Tone } = { label: "On its way", tone: "info" };

/** How a bill stands. One whose payment is on its way is neither open nor late. */
export const stateOf = (i: Invoice): { label: string; tone: Tone } | undefined =>
  i.movingSince ? moving : invoiceStates.find((s) => s.value === i.state);

/** What a paper is called: "Bill INV-2027-0001", "Credit note CN-2027-0001", "Open from bill 90" or "Draft". */
export function paperName(i: Pick<Invoice, "kind" | "number">): string {
  if (!i.number) return "Draft";
  if (i.kind === InvoiceKind.OPENING) return `Open from bill ${i.number}`;
  return `${i.kind === InvoiceKind.CREDIT_NOTE ? "Credit note" : "Bill"} ${i.number}`;
}

/** What is still to be done about a bill, such as "€5.00 are to be paid by January 18, 2027". */
export function owedText(i: Invoice): string {
  if (i.kind === InvoiceKind.CREDIT_NOTE) return `Takes back a part of ${i.correctsNumber}`;
  if (i.state === InvoiceState.DRAFT) return "Not issued yet";
  if (i.state === InvoiceState.SETTLED) return "Nothing is owed";
  if (!i.owed || !i.dueOn) return "";
  if (i.movingSince) {
    return `${moneyText(i.owed)} are on their way since ${formatDate(i.movingSince)}`;
  }
  const by = formatDate(i.dueOn);
  return i.state === InvoiceState.OVERDUE
    ? `${moneyText(i.owed)} should have been paid by ${by}`
    : `${moneyText(i.owed)} to be paid by ${by}`;
}

/** What happened on an account. */
export const movementNames: Record<MovementKind, string> = {
  [MovementKind.UNSPECIFIED]: "Something else",
  [MovementKind.ISSUED]: "Bill",
  [MovementKind.CREDITED]: "Credit note",
  [MovementKind.RECEIVED]: "Payment",
  [MovementKind.APPLIED]: "Credit used",
  [MovementKind.REFUNDED]: "Paid out",
  [MovementKind.WRITTEN_OFF]: "Given up",
  [MovementKind.TAKEN_BACK]: "Payment taken back",
  [MovementKind.OPENING]: "From before",
};

/** A key for a request that must not be done twice, also if it is sent twice. */
export const newKey = () => crypto.randomUUID();

/** A day that a date field has, at midnight in UTC, or undefined for an empty one. */
export const dayOf = (text: string) => (text ? new Date(`${text}T00:00:00Z`) : undefined);

/** A day for a date field. */
export const dayText = (date: Date) => date.toISOString().slice(0, 10);

/** How many days ago a day was that is kept at midnight in UTC, for somebody here. */
export function daysSince(day: Date, now = new Date()): number {
  const today = Date.UTC(now.getFullYear(), now.getMonth(), now.getDate());
  return Math.max(0, Math.round((today - day.getTime()) / 86_400_000));
}

/** A letter about a bill that is not paid in time (ADR-0050), such as "second letter". */
export const letterName = (step: LateStep): string =>
  ({
    [LateStep.UNSPECIFIED]: "",
    [LateStep.FIRST_LETTER]: "first letter",
    [LateStep.SECOND_LETTER]: "second letter",
    [LateStep.LAST_LETTER]: "last letter",
    [LateStep.SUSPENDED]: "letter that it is suspended",
    [LateStep.GOES_ON]: "letter that it goes on",
    [LateStep.ENDS_LETTER]: "letter that the contract ends",
    [LateStep.ENDED]: "letter that the contract has ended",
  })[step];

/** The languages that bills and the emails with them come in. */
export const paperLanguages = [
  { code: "en", name: "English" },
  { code: "de", name: "German (Deutsch)" },
];

export const languageName = (code: string) =>
  code === "de" ? "German" : (paperLanguages.find((l) => l.code === code)?.name ?? "English");
