// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { DomainQuestion, type Holder, HolderSchema } from "@innkeeper/api";
import { type BuyerDraft, hasRegion } from "./buyer.ts";
import type { DomainWords } from "./domainWords.ts";
import type { ShopWords } from "./words.ts";

/** Whose a domain is to be, as it stands in the fields. */
export interface HolderDraft {
  forFirm: boolean;
  firm: string;
  firstName: string;
  lastName: string;
  street: string;
  postcode: string;
  city: string;
  region: string;
  country: string;
  email: string;
  phone: string;
  answers: Partial<Record<DomainQuestion, string>>;
}

export type HolderField = Exclude<keyof HolderDraft, "forFirm" | "answers">;

/** What is known of them already. */
export const holderDraft = (h: Holder | undefined, country: string): HolderDraft => ({
  forFirm: !!h?.firm,
  firm: h?.firm ?? "",
  firstName: h?.firstName ?? "",
  lastName: h?.lastName ?? "",
  street: h?.street ?? "",
  postcode: h?.postcode ?? "",
  city: h?.city ?? "",
  region: h?.region ?? "",
  country: h?.country || country,
  email: h?.email ?? "",
  phone: h?.phone ?? "",
  answers: Object.fromEntries(h?.answers.map((a) => [a.question, a.value]) ?? []),
});

/** Who lives there can have an .eu domain, and so can their citizens wherever they live. */
export const inEurope =
  "AT BE BG CY CZ DE DK EE ES FI FR GR HR HU IE IS IT LI LT LU LV MT NL NO PL PT RO SE SI SK".split(
    " ",
  );

/** What the answers to a question can be. Those about a country are in the list of countries. */
export const answersTo: Partial<Record<DomainQuestion, string[]>> = {
  [DomainQuestion.US_NEXUS]: ["C11", "C12", "C21"],
  [DomainQuestion.US_PURPOSE]: ["P1", "P2", "P3", "P4", "P5"],
};

/** What an ending asks of this holder. */
export const asked = (d: HolderDraft, asks: DomainQuestion[]): DomainQuestion[] =>
  asks.filter((q) => q !== DomainQuestion.EU_CITIZENSHIP || !inEurope.includes(d.country));

/** Whose it is to be, for the control plane. */
export const holderOf = (d: HolderDraft, asks: DomainQuestion[]) =>
  create(HolderSchema, {
    firm: d.forFirm ? d.firm.trim() : "",
    firstName: d.firstName.trim(),
    lastName: d.lastName.trim(),
    street: d.street.trim(),
    postcode: d.postcode.trim(),
    city: d.city.trim(),
    region: hasRegion(d.country) ? d.region.trim() : "",
    country: d.country,
    email: d.email.trim(),
    phone: d.phone.trim(),
    answers: asked(d, asks).map((question) => ({ question, value: d.answers[question] ?? "" })),
  });

/** What is missing, by field, in words for people. */
export function missingInHolder(
  d: HolderDraft,
  w: DomainWords,
  required: ShopWords["required"],
): Partial<Record<HolderField, string>> {
  const out: Partial<Record<HolderField, string>> = {};
  for (const field of Object.keys(w.fields) as HolderField[]) {
    const optional =
      (field === "firm" && !d.forFirm) || (field === "region" && !hasRegion(d.country));
    if (!optional && !d[field].trim()) out[field] = required(w.fields[field]);
  }
  if (!out.email && !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(d.email.trim())) out.email = w.badEmail;
  if (!out.phone && !/^(\+|00)[\d\s()./-]{6,}$/.test(d.phone.trim())) out.phone = w.badPhone;
  return out;
}

/** A name as it stands on a bill, as first and last name. */
export function splitName(name: string): { firstName: string; lastName: string } {
  const all = name.trim().split(/\s+/);
  return { firstName: all.slice(0, -1).join(" "), lastName: all.at(-1) ?? "" };
}

/** Whoever orders, as the holder. What they entered for the domain alone goes before. */
export function buyerAsHolder(b: BuyerDraft, own: HolderDraft): HolderDraft {
  const name = b.firm ? { firstName: "", lastName: "" } : splitName(b.name);
  return {
    ...own,
    forFirm: b.firm,
    firm: b.firm ? b.name : "",
    firstName: own.firstName || name.firstName,
    lastName: own.lastName || name.lastName,
    street: b.street,
    postcode: b.postcode,
    city: b.city,
    region: b.region,
    country: b.country,
    email: b.email,
  };
}
