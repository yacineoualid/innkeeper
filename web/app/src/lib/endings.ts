// SPDX-License-Identifier: AGPL-3.0-only

import {
  type Currency,
  Period,
  type Price,
  type PriceRule,
  type ProposePricesResponse_Proposal,
  Rounding,
  type Tld,
} from "@innkeeper/api";
import { amountExample, decimalText, parseAmount } from "./money.ts";

/** The prices of an ending in one currency, as somebody enters them. */
export interface EndingDraft {
  year: string;
  back: string;
}

/** The price that an ending has now, for a year or for getting a domain back. */
export function offeredPrice(e: Tld, currency: string, period: Period): Price | undefined {
  return e.prices.find((p) => p.amount?.currency === currency && p.period === period);
}

const text = (money: { units: bigint; decimals?: number } | undefined) =>
  money ? decimalText(money.units, money.decimals ?? 2) : "";

/** What the fields show at first: the prices as they are. */
export function endingDrafts(endings: Tld[], currency: string): Record<string, EndingDraft> {
  return Object.fromEntries(
    endings.map((e) => [
      e.id,
      {
        year: text(offeredPrice(e, currency, Period.YEAR)?.amount),
        back: text(offeredPrice(e, currency, Period.ONCE)?.amount),
      },
    ]),
  );
}

/** The fields with what was proposed. An ending of which nothing is known stays as it is. */
export function withProposals(
  drafts: Record<string, EndingDraft>,
  proposals: ProposePricesResponse_Proposal[],
): Record<string, EndingDraft> {
  const out = { ...drafts };
  for (const p of proposals) {
    const was = out[p.tldId];
    if (was) out[p.tldId] = { year: text(p.year), back: p.back ? text(p.back) : was.back };
  }
  return out;
}

/** Whether the prices of an ending in a currency have tax in them. Undefined without any. */
export function taxIn(endings: Tld[], currency: string): boolean | undefined {
  for (const e of endings) {
    const p = offeredPrice(e, currency, Period.YEAR);
    if (p) return p.taxIncluded;
  }
  return undefined;
}

export interface NewEndingPrices {
  tldId: string;
  year?: { units: bigint; currency: string };
  back?: { units: bigint; currency: string };
}

/** The endings whose prices are other ones now, or why a field makes no sense. */
export function changedPrices(
  endings: Tld[],
  drafts: Record<string, EndingDraft>,
  currency: Currency,
  taxIncluded: boolean,
): { prices: NewEndingPrices[] } | { error: string } {
  const prices: NewEndingPrices[] = [];
  const before = endingDrafts(endings, currency.code);
  const sameTax = (taxIn(endings, currency.code) ?? taxIncluded) === taxIncluded;
  for (const e of endings) {
    const draft = drafts[e.id];
    const was = before[e.id];
    if (!draft || !was) continue;
    const made: NewEndingPrices = { tldId: e.id };
    for (const field of ["year", "back"] as const) {
      const entered = draft[field].trim();
      if (!entered) continue;
      const units = parseAmount(entered, currency.decimals);
      if (!units) {
        return { error: `.${e.name}: enter an amount such as ${amountExample(currency)}.` };
      }
      made[field] = { units, currency: currency.code };
    }
    if (made.back && !made.year) return { error: `.${e.name} needs a price for a year, too.` };
    const same = (field: "year" | "back") =>
      (made[field]?.units ?? 0n) === (parseAmount(was[field] || "0", currency.decimals) ?? 0n);
    if (same("year") && same("back") && (sameTax || !made.year)) continue;
    prices.push(made);
  }
  return { prices };
}

/** What somebody wrote as endings: "com, .de  eu". */
export function endingNames(entered: string): string[] {
  return entered.split(/[\s,;]+/).filter(Boolean);
}

export const roundings = [
  { value: Rounding.ROUNDING_90, label: "Up to the next .90" },
  { value: Rounding.ROUNDING_99, label: "Up to the next .99" },
  { value: Rounding.ROUNDING_50, label: "Up to the next .50" },
  { value: Rounding.ROUNDING_WHOLE, label: "Up to a whole amount" },
  { value: Rounding.ROUNDING_NONE, label: "Not at all" },
];

/** The rule as a form has it, in a currency: a fixed sum in another one does not count here. */
export function ruleDraft(rule: PriceRule | undefined, currency: string) {
  const plus = rule?.plus?.currency === currency ? text(rule.plus) : "";
  return {
    percent: String(rule?.percent ?? 30),
    plus,
    rounding: rule?.rounding || Rounding.ROUNDING_90,
  };
}
