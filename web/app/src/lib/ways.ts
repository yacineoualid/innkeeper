// SPDX-License-Identifier: AGPL-3.0-only

import type { Way } from "@innkeeper/api";

/** Names that are not written with their first letter alone in capitals. */
const names: Record<string, string> = {
  amex: "American Express",
  jcb: "JCB",
  unionpay: "UnionPay",
  cartes_bancaires: "Cartes Bancaires",
  diners: "Diners Club",
  eftpos_au: "eftpos",
  paypal: "PayPal",
  revolut_pay: "Revolut Pay",
  amazon_pay: "Amazon Pay",
  twint: "TWINT",
};

const words = {
  en: {
    card: (brand: string, last4: string) => `${brand} card ending in ${last4}`,
    account: (last4: string) => `bank account ending in ${last4}`,
    wallet: (name: string) => `${name} account`,
    credit: "Credit",
  },
  de: {
    card: (brand: string, last4: string) => `${brand}-Karte mit den Endziffern ${last4}`,
    account: (last4: string) => `Bankkonto mit den Endziffern ${last4}`,
    wallet: (name: string) => `${name}-Konto`,
    credit: "Kredit",
  },
};

function title(word: string): string {
  const known = names[word];
  if (known) return known;
  const text = word.replaceAll("_", " ");
  return text.charAt(0).toUpperCase() + text.slice(1);
}

/** What people call a way to pay, such as "Visa card ending in 4242" (ADR-0049). */
export function wayName(
  way: Pick<Way, "kind" | "brand" | "last4">,
  language: "en" | "de" = "en",
): string {
  const w = words[language];
  if (way.kind === "card") return w.card(way.brand ? title(way.brand) : w.credit, way.last4);
  if (way.last4) return w.account(way.last4);
  if (way.kind === "paypal" || way.kind === "link") return w.wallet(title(way.kind));
  return title(way.kind);
}

/** When a card ends, such as "12/2030". Empty for what does not. */
export const wayEnds = (way: Pick<Way, "endsMonth" | "endsYear">): string =>
  way.endsMonth && way.endsYear ? `${String(way.endsMonth).padStart(2, "0")}/${way.endsYear}` : "";
