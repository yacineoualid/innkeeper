// SPDX-License-Identifier: AGPL-3.0-only

import type { Currency, Money } from "@innkeeper/api";

/** An amount in its smallest unit as a number with a point, such as "11.90" (ADR-0045). */
export function decimalText(units: bigint, decimals: number): string {
  const digits = (units < 0n ? -units : units).toString().padStart(decimals + 1, "0");
  const at = digits.length - decimals;
  const text = decimals ? `${digits.slice(0, at)}.${digits.slice(at)}` : digits;
  return units < 0n ? `-${text}` : text;
}

/** An amount for people, such as "€11.90". It is never a fraction on the way. */
export function moneyText(money: Pick<Money, "units" | "currency" | "decimals">, locale?: string) {
  const decimals = money.decimals ?? 2;
  return new Intl.NumberFormat(locale, {
    style: "currency",
    currency: money.currency,
    minimumFractionDigits: decimals,
    maximumFractionDigits: decimals,
  }).format(decimalText(money.units, decimals) as `${number}`);
}

/**
 * What somebody entered as an amount, in the currency's smallest unit: "11.90" and "11,90"
 * are both 1190 cents. Undefined for what could mean two things, such as "1,190".
 */
export function parseAmount(text: string, decimals: number): bigint | undefined {
  const m = /^(\d{1,12})(?:[.,](\d+))?$/.exec(text.trim());
  if (!m?.[1]) return undefined;
  const after = m[2] ?? "";
  if (after.length > decimals) return undefined;
  return BigInt(m[1] + after.padEnd(decimals, "0"));
}

/** How an amount in a currency is entered, for a message. */
export function amountExample({ code, decimals }: Pick<Currency, "code" | "decimals">): string {
  return `${decimals ? `5.${"9".padEnd(decimals, "0")}` : "500"} ${code}`;
}
