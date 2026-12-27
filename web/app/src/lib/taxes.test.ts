// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { InvoiceTaxSchema, SaleKind, type TaxCaution, TaxSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { cautionText, lineRate, parseRate, rateText, taxText } from "./taxes.ts";

describe("rates", () => {
  it("are read and written with up to two digits after the point", () => {
    for (const [rate, text] of [
      [0, "0%"],
      [5, "0.05%"],
      [810, "8.1%"],
      [825, "8.25%"],
      [2000, "20%"],
      [2550, "25.5%"],
      [10000, "100%"],
    ] as const) {
      expect(rateText(rate)).toBe(text);
      expect(parseRate(text)).toBe(rate);
    }
    expect(parseRate(" 25,5 ")).toBe(2550);
    for (const no of ["", "x", "100.01", "1.234", "-1", "1 9", "1e2"]) {
      expect(parseRate(no), no).toBeUndefined();
    }
  });
});

describe("taxText", () => {
  it("has a sentence for each kind of sale", () => {
    const seen = new Set<string>();
    for (const kind of [1, 2, 3, 4, 5, 6, 7, 8] as SaleKind[]) {
      seen.add(taxText(create(TaxSchema, { kind, country: "FI", name: "VAT", rate: 2550 })));
    }
    expect(seen.size).toBe(8);
    expect(seen).toContain("25.5% VAT of Finland, where they are.");
  });

  it("has one for each caution, and none for no caution", () => {
    const texts = [1, 2, 3, 4, 5].map((caution) =>
      cautionText(create(TaxSchema, { caution: caution as TaxCaution })),
    );
    expect(new Set(texts).size).toBe(5);
    expect(texts).not.toContain(undefined);
    expect(cautionText(create(TaxSchema, { kind: SaleKind.HOME }))).toBeUndefined();
  });
});

describe("lineRate", () => {
  const places = (...rates: string[]) =>
    create(InvoiceTaxSchema, {
      tax: { kind: SaleKind.ASKED, name: "Sales tax" },
      places: rates.map((rate) => ({ place: "Somewhere", rate })),
    });

  it("is that of all places together in the USA", () => {
    expect(lineRate(places("4", "4.5", "0.375"))).toBe("8.875%");
    expect(lineRate(places("6.25", "1", "0.75"))).toBe("8%");
    expect(lineRate(places())).toBe("0%");
    expect(lineRate(create(InvoiceTaxSchema, { tax: { rate: 1900 } }))).toBe("19%");
    expect(lineRate(undefined)).toBe("0%");
  });
});
