// SPDX-License-Identifier: AGPL-3.0-only

import { type InvoiceTax, SaleKind, type Tax, TaxCaution, TaxStatus } from "@innkeeper/api";
import { countries } from "./countries.ts";

/** A rate in hundredths of a percent for people, such as "25.5%" (ADR-0046). */
export function rateText(rate: number): string {
  const part = (rate % 100).toString().padStart(2, "0").replace(/0+$/, "");
  return `${Math.floor(rate / 100)}${part && `.${part}`}%`;
}

/** What somebody entered as a rate in percent, in hundredths: "25,5" is 2550. */
export function parseRate(text: string): number | undefined {
  const m = /^(\d{1,3})(?:[.,](\d{1,2}))?\s*%?$/.exec(text.trim());
  if (!m?.[1]) return undefined;
  const rate = Number(m[1]) * 100 + Number((m[2] ?? "").padEnd(2, "0"));
  return rate <= 10000 ? rate : undefined;
}

/** A country by its code, for people. */
export const countryName = (code: string) => countries.find((c) => c.code === code)?.name ?? code;

export const taxStatuses = [
  {
    value: TaxStatus.REGISTERED,
    label: "I charge tax",
    hint: "You are registered with the tax office.",
  },
  {
    value: TaxStatus.SMALL,
    label: "I am a small enterprise",
    hint: "You are let off, and charge none.",
  },
  {
    value: TaxStatus.UNTAXED,
    label: "There is no such tax",
    hint: "Where you are, hosting is not taxed.",
  },
];

/** How a sale is taxed, in a sentence. */
export function taxText(tax: Tax): string {
  const rate = `${rateText(tax.rate)} ${tax.name}`;
  switch (tax.kind) {
    case SaleKind.HOME:
      return `${rate} of ${countryName(tax.country)}, where you are.`;
    case SaleKind.ABROAD:
      return `${rate} of ${countryName(tax.country)}, where they are.`;
    case SaleKind.OWN:
      return `${rate} of ${countryName(tax.country)}, as you entered it.`;
    case SaleKind.REVERSE:
      return `No tax on the invoice: the firm pays it in ${countryName(tax.country)} itself.`;
    case SaleKind.OUTSIDE:
      return "No tax: they are outside the area of your country's tax.";
    case SaleKind.EXEMPT:
      return "No tax, as you are a small enterprise.";
    case SaleKind.ASKED:
      return "The sales tax of their state and city in the USA comes on top. Stripe says it for each bill.";
    default:
      return "No tax.";
  }
}

/** What stands behind a price on which a tax of the USA comes. Nobody knows it before the bill is
 * written. */
export const plusTax = (plus: boolean | undefined) => (plus ? " plus sales tax" : "");

/** Whether a tax of the USA comes on top of what is taxed so. */
export const onTop = (tax: Tax | undefined) => tax?.kind === SaleKind.ASKED;

/** The rate of a line on a bill: where several places tax it, all of them together. */
export function lineRate(t: InvoiceTax | undefined): string {
  if (!onTop(t?.tax)) return rateText(t?.tax?.rate ?? 0);
  const digits = Math.max(0, ...(t?.places ?? []).map((p) => (p.rate.split(".")[1] ?? "").length));
  const sum = (t?.places ?? []).reduce((all, p) => all + Number(p.rate), 0);
  return `${Number(sum.toFixed(digits))}%`;
}

/** What the seller should know about a sale, or nothing. */
export function cautionText(tax: Tax): string | undefined {
  switch (tax.caution) {
    case TaxCaution.NEEDS_ONE_STOP:
      return "Consumers in the EU pay the tax of their country from the first sale on. You have not said that you are in the One-Stop-Shop.";
    case TaxCaution.NEEDS_REGISTRATION:
      return "Their country may want you to register there and charge its tax. Ask your tax adviser.";
    case TaxCaution.NOT_PROVEN:
      return "The firm would pay the tax itself if its VAT number were found good. Until then, it pays as a consumer would.";
    case TaxCaution.OWN_RULES:
      return "This region has rules of its own. Whether you owe something there is a question for your tax adviser.";
    case TaxCaution.UNKNOWN:
      return "Nobody said yet where they are, or no rate is known for their place.";
    default:
      return undefined;
  }
}
