// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { BuyerSchema } from "@innkeeper/api";
import type { ShopWords } from "./words.ts";

/** Who orders, as it stands in the fields. */
export interface BuyerDraft {
  email: string;
  firm: boolean;
  name: string;
  taxNumber: string;
  street: string;
  postcode: string;
  city: string;
  region: string;
  country: string;
}

export type BuyerField = Exclude<keyof BuyerDraft, "firm">;

export const emptyBuyer = (country: string): BuyerDraft => ({
  email: "",
  firm: false,
  name: "",
  taxNumber: "",
  street: "",
  postcode: "",
  city: "",
  region: "",
  country,
});

/** Countries whose addresses have a state or a province. */
const withRegion = new Set(["AU", "BR", "CA", "CN", "IN", "MX", "MY", "US"]);
export const hasRegion = (country: string) => withRegion.has(country);

// Some countries have no postcodes.
const withoutPostcode = new Set(["AE", "AG", "BS", "HK", "IE", "JM", "PA", "QA"]);

/** Who orders, for the control plane. */
export const buyerOf = (d: BuyerDraft, language: string) =>
  create(BuyerSchema, {
    firm: d.firm,
    name: d.name.trim(),
    email: d.email.trim(),
    taxNumber: d.firm ? d.taxNumber.trim() : "",
    language,
    address: {
      lines: d.street.trim() ? [d.street.trim()] : [],
      postcode: d.postcode.trim(),
      city: d.city.trim(),
      region: hasRegion(d.country) ? d.region.trim() : "",
      country: d.country,
    },
  });

/** What decides about the price: a change of anything else asks for none. */
export function priceKey(d: BuyerDraft, voucher: string): string {
  const all = [d.firm, d.country, d.firm ? d.taxNumber.trim() : ""];
  // In some countries, the tax hangs on the state and the place.
  if (hasRegion(d.country)) all.push(d.region.trim(), d.postcode.trim(), d.city.trim(), !!d.street);
  // A voucher may be for those who are new here.
  if (voucher) all.push(d.email.trim().toLowerCase());
  return JSON.stringify(all);
}

/** What is missing, by field, in words for people. */
export function missingIn(d: BuyerDraft, w: ShopWords): Partial<Record<BuyerField, string>> {
  const out: Partial<Record<BuyerField, string>> = {};
  const need = (field: BuyerField, what: string) => {
    if (!d[field].trim()) out[field] = w.required(what);
  };
  need("email", w.email);
  if (!out.email && !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(d.email.trim())) out.email = w.badEmail;
  need("name", d.firm ? w.firm : w.name);
  need("street", w.street);
  if (!withoutPostcode.has(d.country)) need("postcode", w.postcode);
  need("city", w.city);
  if (d.country === "US") need("region", w.region);
  need("country", w.country);
  return out;
}
