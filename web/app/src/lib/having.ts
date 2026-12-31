// SPDX-License-Identifier: AGPL-3.0-only

import { ProductKind, type Subscription } from "@innkeeper/api";
import { calendarDay, inWords } from "./format.ts";
import { moneyText } from "./money.ts";
import { periods } from "./sales.ts";
import { onTop } from "./taxes.ts";

const many = (n: number, one: string, several: string) =>
  n === 0 ? "" : n === 1 ? one : `${inWords(n).toLowerCase()} ${several}`;

/** All that somebody has, in a sentence or two. */
export function hasText(now: readonly Subscription[]): string {
  if (now.length === 0) return "";
  const of = (kind: ProductKind) => now.filter((s) => s.kind === kind).length;
  const known = [
    many(of(ProductKind.HOSTING), "a plan", "plans"),
    many(of(ProductKind.DOMAIN), "a domain", "domains"),
    many(of(ProductKind.EXTRA), "an extra", "extras"),
    many(of(ProductKind.RESELLING), "a place as a reseller", "places as a reseller"),
  ].filter(Boolean);
  const rest =
    now.length -
    [ProductKind.HOSTING, ProductKind.DOMAIN, ProductKind.EXTRA, ProductKind.RESELLING].reduce(
      (sum, k) => sum + of(k),
      0,
    );
  const all = [...known, many(rest, "something else", "other things")].filter(Boolean);
  const last = all.pop() ?? "";
  const list = all.length > 0 ? `${all.join(", ")} and ${last}` : last;
  const goesOn = now.every((s) => s.renews && !s.endsOn);
  return `${list.charAt(0).toUpperCase()}${list.slice(1)}.${goesOn ? " All of it goes on by itself until you end it." : ""}`;
}

/** What somebody pays for it: the amount, for how long that is, and what of it is tax. */
export function priceParts(
  s: Pick<Subscription, "price" | "agreed" | "tax" | "pays">,
): { amount: string; after: string; tax: string } | undefined {
  const { price, agreed, tax, pays } = s;
  const money = pays?.gross && pays.gross.units > 0n ? pays.gross : (agreed ?? price?.amount);
  if (!price || !money) return undefined;
  const after = periods.find((p) => p.value === price.period)?.after ?? "";
  const known = tax && pays?.gross && pays.gross.units > 0n && !onTop(tax);
  return {
    amount: money.units === 0n ? "Free" : moneyText(money),
    after: onTop(tax) ? `${after}, plus tax` : after,
    tax: !known
      ? ""
      : pays.tax && pays.tax.units > 0n
        ? `with ${moneyText(pays.tax)} ${tax.name}`
        : "without tax",
  };
}

/** Until when it is billed or theirs, in a few words. */
export function untilText(s: Subscription): string {
  if (s.endsOn) {
    return s.becomes
      ? `Until ${calendarDay(s.endsOn)}, and then ${s.becomes}`
      : `Ends on ${calendarDay(s.endsOn)}`;
  }
  return s.billedTo ? `Until ${calendarDay(s.billedTo)}` : "";
}
