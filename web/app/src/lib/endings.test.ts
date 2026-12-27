// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { type Currency, CurrencySchema, Period, Rounding, TldSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  changedPrices,
  endingDrafts,
  endingNames,
  ruleDraft,
  taxIn,
  withProposals,
} from "./endings.ts";

const euro: Currency = create(CurrencySchema, { code: "EUR", name: "Euro", decimals: 2 });
const price = (period: Period, units: bigint, currency = "EUR", taxIncluded = true) => ({
  period,
  amount: { units, currency },
  taxIncluded,
});
const tld = (id: string, prices: NonNullable<MessageInitShape<typeof TldSchema>["prices"]> = []) =>
  create(TldSchema, { id, name: id, prices });

const com = tld("com", [price(Period.YEAR, 1690n), price(Period.ONCE, 14090n)]);
const de = tld("de", [price(Period.YEAR, 690n), price(Period.YEAR, 900n, "USD")]);
const eu = tld("eu");

describe("prices of endings in a form", () => {
  it("begins with those that are offered", () => {
    expect(endingDrafts([com, de, eu], "EUR")).toEqual({
      com: { year: "16.90", back: "140.90" },
      de: { year: "6.90", back: "" },
      eu: { year: "", back: "" },
    });
    expect(endingDrafts([de], "USD")).toEqual({ de: { year: "9.00", back: "" } });
    expect(taxIn([eu, com], "EUR")).toBe(true);
    expect(taxIn([com], "USD")).toBeUndefined();
  });

  it("sends only what is another price now", () => {
    const drafts = endingDrafts([com, de, eu], "EUR");
    expect(changedPrices([com, de, eu], drafts, euro, true)).toEqual({ prices: [] });
    // The same price, written in another way.
    const same = { ...drafts, com: { year: "16,9", back: "140.90" } };
    expect(changedPrices([com, de, eu], same, euro, true)).toEqual({ prices: [] });
    const other = { ...drafts, com: { year: "17", back: "" }, eu: { year: "8.90", back: "" } };
    expect(changedPrices([com, de, eu], other, euro, true)).toEqual({
      prices: [
        { tldId: "com", year: { units: 1700n, currency: "EUR" } },
        { tldId: "eu", year: { units: 890n, currency: "EUR" } },
      ],
    });
    // With the tax on top, all of them are other prices.
    const onTop = changedPrices([com, de, eu], drafts, euro, false);
    expect("prices" in onTop && onTop.prices.map((p) => p.tldId)).toEqual(["com", "de"]);
  });

  it("says what makes no sense", () => {
    const wrong = (year: string, back = "") =>
      changedPrices([com], { com: { year, back } }, euro, true);
    expect(wrong("1,234.50")).toEqual({ error: ".com: enter an amount such as 5.90 EUR." });
    expect(wrong("0")).toHaveProperty("error");
    expect(wrong("abc")).toHaveProperty("error");
    expect(wrong("", "140")).toEqual({ error: ".com needs a price for a year, too." });
  });

  it("takes proposals over, and leaves the others as they are", () => {
    const drafts = endingDrafts([com, de], "EUR");
    const proposals = [
      { tldId: "com", year: { units: 1890n, currency: "EUR", decimals: 2 } },
      { tldId: "gone", year: { units: 1n, currency: "EUR", decimals: 2 } },
    ];
    // biome-ignore lint/suspicious/noExplicitAny: as they come over the wire
    expect(withProposals(drafts, proposals as any)).toEqual({
      com: { year: "18.90", back: "140.90" },
      de: { year: "6.90", back: "" },
    });
  });

  it("reads endings as people write them", () => {
    expect(endingNames(" .com, .de;eu\n shop ")).toEqual([".com", ".de", "eu", "shop"]);
    expect(endingNames(" , ")).toEqual([]);
  });

  it("does not take a sum in another currency for one in this", () => {
    const rule = {
      percent: 10,
      plus: { units: 100n, currency: "USD", decimals: 2 },
      rounding: Rounding.ROUNDING_99,
      taxIncluded: true,
    };
    // biome-ignore lint/suspicious/noExplicitAny: as they come over the wire
    const draft = (currency: string) => ruleDraft(rule as any, currency);
    expect(draft("USD")).toEqual({ percent: "10", plus: "1.00", rounding: Rounding.ROUNDING_99 });
    expect(draft("EUR").plus).toBe("");
    expect(ruleDraft(undefined, "EUR").rounding).toBe(Rounding.ROUNDING_90);
  });
});
