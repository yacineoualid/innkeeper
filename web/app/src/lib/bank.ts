// SPDX-License-Identifier: AGPL-3.0-only

import { type BankEntry, BankMatch } from "@innkeeper/api";
import { moneyText } from "./money.ts";

export type BankColumn =
  | "date"
  | "amount"
  | "payer"
  | "account"
  | "text"
  | "text2"
  | "kind"
  | "currency";

/** What the columns of a bank's table can be. */
export const bankColumns: { id: BankColumn; label: string; hint?: string; needed?: boolean }[] = [
  { id: "date", label: "Day", needed: true },
  { id: "amount", label: "Amount", hint: "That of money which came.", needed: true },
  { id: "payer", label: "Who paid" },
  { id: "account", label: "Their account" },
  { id: "text", label: "What they wrote" },
  { id: "text2", label: "And more of it", hint: "If the bank has two columns." },
  { id: "kind", label: "Came or went", hint: "If the amounts do not say it." },
  { id: "currency", label: "Currency", hint: "None: that of your account." },
];

/** Why Innkeeper thinks that a payment is for a bill. */
export function matchText(e: BankEntry): string {
  const paid = e.invoiceId !== "" && e.owed?.units === 0n;
  const less = e.owed && e.amount && e.owed.units > 0n && e.owed.units !== e.amount.units;
  const more = paid
    ? " The bill is paid already, so this becomes credit."
    : less
      ? ` ${e.owed && moneyText(e.owed)} are owed for it.`
      : "";
  switch (e.match) {
    case BankMatch.REFERENCE:
      return `The bill's reference is in the transfer.${more}`;
    case BankMatch.NUMBER:
      return `The bill's number is in the transfer.${more}`;
    case BankMatch.NAME:
      return "The amount and the name are right.";
    case BankMatch.ACCOUNT:
      return e.invoiceId
        ? "They paid from this account before, and the amount is right."
        : "They paid from this account before. No open bill has this amount.";
    case BankMatch.AMOUNT:
      return "Only the amount is right.";
    case BankMatch.PAYOUT:
      return "The amount and the day are those of a payout. It is in your books already.";
    default:
      return "No bill fits.";
  }
}
