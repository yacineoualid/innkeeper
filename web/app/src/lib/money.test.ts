// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { amountExample, decimalText, moneyText, parseAmount } from "./money.ts";

describe("money", () => {
  it("writes amounts in the currency's own way", () => {
    expect(moneyText({ units: 1190n, currency: "EUR", decimals: 2 }, "en")).toBe("€11.90");
    expect(moneyText({ units: 1190n, currency: "JPY", decimals: 0 }, "en")).toBe("¥1,190");
    expect(moneyText({ units: 1190n, currency: "TND", decimals: 3 }, "en")).toMatch(/^TND.1\.190$/);
    expect(moneyText({ units: -5n, currency: "USD", decimals: 2 }, "en")).toBe("-$0.05");
    // The browser would write some without the cents that they have.
    expect(moneyText({ units: 150050n, currency: "HUF", decimals: 2 }, "en")).toMatch(
      /^HUF.1,500\.50$/,
    );
  });

  it("loses nothing of large ones", () => {
    expect(decimalText(9_007_199_254_740_993n, 2)).toBe("90071992547409.93");
    expect(moneyText({ units: 9_007_199_254_740_993n, currency: "EUR", decimals: 2 }, "en")).toBe(
      "€90,071,992,547,409.93",
    );
  });

  it("reads what people enter, and never guesses", () => {
    for (const [text, decimals, units] of [
      ["11.90", 2, 1190n],
      ["11,90", 2, 1190n],
      [" 11.9 ", 2, 1190n],
      ["11", 2, 1100n],
      ["0", 2, 0n],
      ["500", 0, 500n],
      ["1.190", 3, 1190n],
      ["1,190", 2, undefined],
      ["1.190,00", 2, undefined],
      ["1 190", 2, undefined],
      ["500.00", 0, undefined],
      ["11.905", 2, undefined],
      ["-5", 2, undefined],
      ["", 2, undefined],
      ["5 €", 2, undefined],
      ["1e3", 2, undefined],
    ] as const) {
      expect(parseAmount(text, decimals), `${text} with ${decimals}`).toBe(units);
    }
  });

  it("goes there and back", () => {
    for (const decimals of [0, 2, 3]) {
      for (const units of [0n, 1n, 9n, 10n, 99n, 1000n, 123_456_789n]) {
        expect(parseAmount(decimalText(units, decimals), decimals)).toBe(units);
      }
    }
  });

  it("shows how to enter one", () => {
    expect(amountExample({ code: "EUR", decimals: 2 })).toBe("5.90 EUR");
    expect(amountExample({ code: "JPY", decimals: 0 })).toBe("500 JPY");
  });
});
