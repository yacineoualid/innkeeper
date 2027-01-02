// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import {
  type Money,
  Period,
  type Price,
  type Product,
  type ProductDetails,
  ProductDetailsSchema,
  type ProductIncome,
  ProductKind,
  type ReadNumbersResponse,
  Shelf,
} from "@innkeeper/api";
import type { BadgeTone } from "@innkeeper/ui";
import { moneyText } from "./money.ts";
import { extrasText, periods } from "./sales.ts";

export const shelfTones: Record<Shelf, BadgeTone> = {
  [Shelf.UNSPECIFIED]: "neutral",
  [Shelf.PREPARING]: "info",
  [Shelf.ON_SALE]: "success",
  [Shelf.ON_REQUEST]: "neutral",
  [Shelf.RETIRED]: "neutral",
};

/** What a product does, in a line. */
export function whatItIs(p: Product): string {
  switch (p.kind) {
    case ProductKind.HOSTING:
      return `A project with the plan ${p.planName}`;
    case ProductKind.EXTRA:
      return `An extra: ${extrasText(p.extras)}`;
    case ProductKind.RESELLING:
      return `Being a reseller, with the plan ${p.resellerPlanName}`;
    default:
      return p.byHand ? "Work that people do" : "Only on the bill";
  }
}

/** The kinds as the list of products tells them apart. */
export type ProductGroup = "all" | "hosting" | "extras" | "other";
export const productGroups: { id: ProductGroup; label: string }[] = [
  { id: "all", label: "All" },
  { id: "hosting", label: "Hosting" },
  { id: "extras", label: "Extras" },
  { id: "other", label: "Something else" },
];
export const isIn = (p: Product, group: ProductGroup): boolean =>
  group === "all" ||
  (group === "hosting" && p.kind === ProductKind.HOSTING) ||
  (group === "extras" && p.kind === ProductKind.EXTRA) ||
  (group === "other" && ![ProductKind.HOSTING, ProductKind.EXTRA].includes(p.kind));

const priceOf = (p: Product, period: Period, currency: string): Price | undefined =>
  p.prices.find((x) => x.period === period && x.amount?.currency === currency);

const short = (p: Price) => (p.amount?.units === 0n ? "Free" : p.amount ? moneyText(p.amount) : "");

/** What a product costs each month and each year in a currency, and which other prices it has. */
export function pricesIn(p: Product, currency: string) {
  const month = priceOf(p, Period.MONTH, currency);
  const year = priceOf(p, Period.YEAR, currency);
  const others = p.prices
    .filter((x) => x !== month && x !== year)
    .map((x) => `${short(x)} ${periods.find((y) => y.value === x.period)?.after ?? ""}`.trim());
  return { month: month && short(month), year: year && short(year), others };
}

/** What a product brings each month, in each currency, and how many of it end. */
export function bringsOf(numbers: ReadNumbersResponse | undefined, productId: string) {
  const all = (numbers?.currencies ?? [])
    .flatMap((c) => c.products)
    .filter((p: ProductIncome) => p.productId === productId);
  return {
    monthly: all.map((p) => p.monthly).filter((m): m is Money => m !== undefined),
    ending: all.reduce((n, p) => n + p.ending, 0),
  };
}

/** What a product is now, to change a part of it: the server takes all of it at once. */
export const detailsOf = (
  p: Product,
  change: Partial<Omit<ProductDetails, "$typeName" | "$unknown">> = {},
): ProductDetails =>
  create(ProductDetailsSchema, {
    name: p.name,
    description: p.description,
    shelf: p.shelf,
    planId: p.planId,
    resellerPlanId: p.resellerPlanId,
    extras: p.extras,
    byHand: p.byHand,
    words: p.words,
    ...change,
  });

/** How many are on sale, and how many customers have something. */
export function productsText(products: readonly Product[], customers: number): string {
  const sale = products.filter((p) => p.shelf === Shelf.ON_SALE).length;
  const first = sale === 0 ? "Nothing is on sale." : `${sale} on sale.`;
  if (customers === 0) return first;
  return `${first} ${customers === 1 ? "One customer has" : `${customers} customers have`} something that renews.`;
}
