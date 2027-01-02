// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import {
  type Currency,
  type Limit,
  LimitKind,
  LimitSchema,
  type NewPrice,
  NewPriceSchema,
  Period,
  type Price,
  ProductKind,
  Shelf,
  type Subscription,
} from "@innkeeper/api";
import { amountExample, decimalText, moneyText, parseAmount } from "./money.ts";
import {
  describeLimit,
  type LimitInfo,
  limitInfo,
  limitKinds,
  limitName,
  type PlanDraft,
} from "./plans.ts";
import { onTop, plusTax, rateText } from "./taxes.ts";

/** The sections of the page about sales, in their order. */
export const salesSections = [
  { id: "products", label: "Products" },
  { id: "orders", label: "Orders" },
  { id: "shop", label: "Shop" },
  { id: "vouchers", label: "Vouchers" },
  { id: "domains", label: "Domains" },
  { id: "renewals", label: "Renewals" },
  { id: "bills", label: "Bills" },
  { id: "payments", label: "Payments" },
  { id: "not-paid", label: "Not paid" },
  { id: "ways-to-pay", label: "Ways to pay" },
  { id: "numbers", label: "Numbers" },
  { id: "taxes", label: "Taxes" },
  { id: "books", label: "Books" },
  { id: "terms", label: "Terms" },
  { id: "seller", label: "Seller" },
  { id: "whmcs", label: "From WHMCS" },
] as const;

export type SalesSection = (typeof salesSections)[number]["id"];

/** The section that an address names: the products without one, undefined for an unknown one. */
export function salesSection(part: string | undefined): SalesSection | undefined {
  if (!part) return "products";
  return salesSections.find((s) => s.id === part)?.id;
}

export const productKinds = [
  {
    value: ProductKind.HOSTING,
    label: "Hosting",
    hint: "The place for a project with a plan.",
  },
  {
    value: ProductKind.EXTRA,
    label: "Extra",
    hint: "More of something for a project, such as disk space.",
  },
  {
    value: ProductKind.OTHER,
    label: "Something else",
    hint: "Only on the bill, such as an hour of work.",
  },
  {
    value: ProductKind.RESELLING,
    label: "Being a reseller",
    hint: "Whoever has it has customers of their own here, as many as a plan for resellers says.",
  },
];

export const shelves = [
  {
    value: Shelf.PREPARING,
    label: "Being prepared",
    hint: "Nobody can get it yet.",
  },
  { value: Shelf.ON_SALE, label: "On sale", hint: "For everybody, once there is a shop." },
  { value: Shelf.ON_REQUEST, label: "On request", hint: "For customers to whom you give it." },
  { value: Shelf.RETIRED, label: "Retired", hint: "Nobody gets it any more. Who has it keeps it." },
];

export const shelfLabel = (shelf: Shelf) => shelves.find((s) => s.value === shelf)?.label ?? "";

/** Each period as a choice, and after an amount. */
export const periods = [
  { value: Period.ONCE, label: "Once", after: "once" },
  { value: Period.MONTH, label: "Each month", after: "a month" },
  { value: Period.QUARTER, label: "Every 3 months", after: "every 3 months" },
  { value: Period.HALF_YEAR, label: "Every 6 months", after: "every 6 months" },
  { value: Period.YEAR, label: "Each year", after: "a year" },
  { value: Period.TWO_YEARS, label: "Every 2 years", after: "every 2 years" },
  { value: Period.THREE_YEARS, label: "Every 3 years", after: "every 3 years" },
];

/** A price for people, such as "€5.00 a month, and €9.00 at the beginning, with tax". */
export function priceText(price: Price): string {
  if (!price.amount) return "";
  const free = price.amount.units === 0n;
  const amount = free ? "Free" : moneyText(price.amount);
  const after = periods.find((p) => p.value === price.period)?.after ?? "";
  const setup = price.setup ? `, and ${moneyText(price.setup)} at the beginning` : "";
  if (free && !setup) return `Free (${price.amount.currency}, ${after})`;
  return `${amount} ${after}${setup}, ${price.taxIncluded ? "with tax" : "plus tax"}`;
}

/** What an extra gives, such as "10 GiB more disk space · 5 more mailboxes". */
export function extrasText(extras: Pick<Limit, "kind" | "most">[]): string {
  return extras
    .map((l) => {
      const info = limitInfo(l.kind);
      if (!info) return "more of something";
      if (l.kind === LimitKind.CPU) return `${describeLimit(l)} more`;
      const amount = info.factor === 1 ? (l.most ?? 0n).toLocaleString("en") : describeLimit(l);
      // "Disk space", but not "PHP requests at once".
      const name = limitName(info).replace(/^[A-Z](?=[a-z])/, (first) => first.toLowerCase());
      return `${amount} more ${name}`;
    })
    .join(" · ");
}

/** The kinds of which there can be more: all that have a number. */
export const extraKinds: LimitInfo[] = limitKinds.filter((k) => !k.choice);

/** The extras that a draft gives, or why it gives none. An empty field is none. */
export function extrasOf(draft: PlanDraft): { extras: Limit[] } | { error: string } {
  const extras: Limit[] = [];
  for (const info of extraKinds) {
    const text = draft[info.kind]?.trim();
    if (!text) continue;
    const n = Number(text);
    if (!(n > 0 && n <= info.max) || (!info.fractions && !Number.isInteger(n))) {
      return {
        error: `${limitName(info)}: enter ${info.fractions ? "a number" : "a whole number"} up to ${info.max.toLocaleString("en")}, or nothing.`,
      };
    }
    extras.push(
      create(LimitSchema, { kind: info.kind, most: BigInt(Math.round(n * info.factor)) }),
    );
  }
  if (extras.length === 0) return { error: "Say of what there is more, and how much." };
  return { extras };
}

/**
 * What a customer pays for something, such as "€4.00 a month, with €0.64 VAT (19%)". As long
 * as nobody said who sells, it is the price as it is: "€4.00 a month, with tax".
 */
export function paysText({
  price,
  agreed,
  tax,
  pays,
}: Pick<Subscription, "price" | "agreed" | "tax" | "pays">): string {
  if (!price) return "";
  if (!tax || !pays?.gross || pays.gross.units === 0n) {
    return priceText(agreed ? { ...price, amount: agreed } : price);
  }
  const after = periods.find((p) => p.value === price.period)?.after ?? "";
  if (onTop(tax)) return `${moneyText(pays.gross)} ${after}${plusTax(true)}`;
  const part =
    pays.tax && pays.tax.units > 0n
      ? `with ${moneyText(pays.tax)} ${tax.name} (${rateText(tax.rate)})`
      : "without tax";
  return `${moneyText(pays.gross)} ${after}, ${part}`;
}

/** A price as a form has it. */
export interface PriceDraft {
  /** Tells the rows of the form apart. */
  key: number;
  currency: string;
  period: Period;
  amount: string;
  setup: string;
  taxIncluded: boolean;
}

/** The prices as a form shows them. */
export function priceDrafts(prices: Price[]): PriceDraft[] {
  return prices.map((p, key) => ({
    key,
    currency: p.amount?.currency ?? "",
    period: p.period,
    amount: decimalText(p.amount?.units ?? 0n, p.amount?.decimals ?? 2),
    setup: p.setup ? decimalText(p.setup.units, p.setup.decimals ?? 2) : "",
    taxIncluded: p.taxIncluded,
  }));
}

/** The prices that a form gives, or why it gives none. */
export function pricesOf(
  drafts: PriceDraft[],
  currencies: Currency[],
): { prices: NewPrice[] } | { error: string } {
  const prices: NewPrice[] = [];
  for (const d of drafts) {
    const currency = currencies.find((c) => c.code === d.currency);
    if (!currency) return { error: "Choose a currency for each price." };
    const { code, decimals } = currency;
    const label = periods.find((p) => p.value === d.period)?.label.toLowerCase();
    const units = parseAmount(d.amount, decimals);
    // What is paid once has no fee besides, whatever its field had before.
    const fee =
      d.setup.trim() === "" || d.period === Period.ONCE ? 0n : parseAmount(d.setup, decimals);
    if (units === undefined || fee === undefined) {
      return {
        error: `The price in ${code}, ${label}: enter amounts such as ${amountExample(currency)}, without anything between thousands.`,
      };
    }
    if (prices.some((p) => p.period === d.period && p.amount?.currency === code)) {
      return { error: `There are two prices in ${code}, ${label}. Take one away.` };
    }
    prices.push(
      create(NewPriceSchema, {
        period: d.period,
        amount: { units, currency: code, decimals },
        setup: fee > 0n ? { units: fee, currency: code, decimals } : undefined,
        taxIncluded: d.taxIncluded,
      }),
    );
  }
  return { prices };
}
