// SPDX-License-Identifier: AGPL-3.0-only

import { timestampMs } from "@bufbuild/protobuf/wkt";
import {
  type InvoiceTax,
  type ReadTaxesResponse,
  SaleKind,
  type Tax,
  TaxCaution,
  type TaxRate,
  TaxStatus,
} from "@innkeeper/api";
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

const withThe =
  "AE BS CC CD CF CK DO FK FO GB GM IM IO KM KY MH MP MV NL PH SB TC TF UM US VA VG VI".split(" ");

/** The same within a sentence, such as "the United Kingdom". */
export const inSentence = (code: string) =>
  `${withThe.includes(code) ? "the " : ""}${countryName(code)}`;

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
      return `${rate} of ${inSentence(tax.country)}, where you are.`;
    case SaleKind.ABROAD:
      return `${rate} of ${inSentence(tax.country)}, where they are.`;
    case SaleKind.OWN:
      return `${rate} of ${inSentence(tax.country)}, as you entered it.`;
    case SaleKind.REVERSE:
      return `No tax on the invoice: the firm pays it in ${inSentence(tax.country)} itself.`;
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

/** Where a rate holds, for people. */
export const placeOf = (r: TaxRate) =>
  r.region ? `${r.region}, ${countryName(r.country)}` : countryName(r.country);

/** The rate that holds in a country now: the seller's own before the one that comes with Innkeeper. */
export function rateIn(t: ReadTaxesResponse, country: string, now = Date.now()) {
  const holds = (all: TaxRate[]) =>
    all
      .filter(
        (r) =>
          r.country === country && !r.region && (!r.holdsFrom || timestampMs(r.holdsFrom) <= now),
      )
      .toSorted(
        (a, b) =>
          (a.holdsFrom ? timestampMs(a.holdsFrom) : 0) -
          (b.holdsFrom ? timestampMs(b.holdsFrom) : 0),
      )
      .at(-1);
  return holds(t.rates) ?? holds(t.known);
}

/** What the seller said about taxes, each as a sentence, with what it means. */
export interface TaxRule {
  holds: string;
  means: string;
}

/** How the seller stands at home. */
export function atHome(t: ReadTaxesResponse): TaxRule {
  const where = inSentence(t.country);
  switch (t.settings?.status) {
    case TaxStatus.SMALL:
      return {
        holds: "You are a small enterprise, and charge no tax",
        means: t.settings.note
          ? `Your bills say: “${t.settings.note}”`
          : "The law of your country says what your bills have to say about it.",
      };
    case TaxStatus.UNTAXED:
      return { holds: `There is no such tax in ${where}`, means: "Your bills have none." };
    default: {
      const r = rateIn(t, t.country);
      return {
        holds: r
          ? `You charge ${rateText(r.rate)} ${r.name} in ${where}`
          : `You charge tax in ${where}`,
        means: r
          ? "You are registered with the tax office there."
          : "No rate is known for it. Add yours below.",
      };
    }
  }
}

/** What consumers in the EU pay. */
export function inTheEu(t: ReadTaxesResponse): TaxRule {
  if (t.settings?.oneStop) {
    return {
      holds: "You are in the One-Stop-Shop",
      means: "Consumers pay the tax of their country.",
    };
  }
  return {
    holds: "You are not in the One-Stop-Shop",
    means: t.inEu
      ? "Consumers pay the tax of your country. That is right up to 10,000 euros of such sales a year."
      : "Consumers there have to pay the tax of their country, from the first sale on.",
  };
}

/** Where else the seller is registered. */
export function elsewhere(t: ReadTaxesResponse): TaxRule {
  const all = t.settings?.elsewhere ?? [];
  if (all.length === 0) {
    return {
      holds: "You are registered nowhere else",
      means: "Such as in the United Kingdom, Switzerland or Norway.",
    };
  }
  const names = all.map(inSentence);
  const rates = all.flatMap((c) => {
    const r = rateIn(t, c);
    return r
      ? [`${rateText(r.rate)} ${r.name}${all.length > 1 ? ` in ${inSentence(c)}` : ""}`]
      : [];
  });
  return {
    holds: `You are registered in ${listed(names)}`,
    means:
      rates.length > 0
        ? `Consumers there pay ${listed(rates)}.`
        : "No rate is known for them. Add yours below.",
  };
}

const listed = (all: string[]) =>
  all.length < 2 ? all.join("") : `${all.slice(0, -1).join(", ")} and ${all.at(-1)}`;

/** A buyer with whom one tries a sale. */
export interface Buyer {
  id: string;
  label: string;
  /** In a sentence, such as "A private person in France". */
  who: string;
  country: string;
  firm: boolean;
}

/** Those who are worth a look: at home, in the EU as a person and as a firm, and outside. */
export function buyersToTry(t: ReadTaxesResponse): Buyer[] {
  const other = t.country === "FR" ? "DE" : "FR";
  const far = t.country === "NO" ? "CH" : "NO";
  const person = (country: string): Buyer => ({
    id: country,
    label: `Somebody in ${inSentence(country)}`,
    who: `A private person in ${inSentence(country)}`,
    country,
    firm: false,
  });
  return [
    person(t.country),
    person(other),
    {
      id: `${other}-firm`,
      label: `A firm in ${inSentence(other)}`,
      who: `A firm in ${inSentence(other)} with a good VAT number`,
      country: other,
      firm: true,
    },
    person(far),
  ];
}
