// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { amountText, dollars, parseAmount } from "./ai.ts";

describe("amounts", () => {
  it("writes them", () => {
    expect([0n, 5n, 4_200_000n, 12_345_678n].map(dollars)).toEqual([
      "$0.00",
      "less than $0.01",
      "$4.20",
      "$12.34",
    ]);
    expect([4_000_000n, 75_000n, 0n].map(amountText)).toEqual(["4", "0.075", "0"]);
  });

  it("reads them", () => {
    for (const [text, want] of [
      ["4", 4_000_000n],
      [" $2,50 ", 2_500_000n],
      ["0.075", 75_000n],
      ["", undefined],
      ["-1", undefined],
      ["1e9", undefined],
      ["1.2.3", undefined],
      ["12345678", undefined],
    ] as const) {
      expect(parseAmount(text)).toBe(want);
    }
  });
});
