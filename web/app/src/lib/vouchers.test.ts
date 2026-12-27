// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Period, VoucherKind, VoucherSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { forHowLong, isOver, offText, parsePercent, percentText } from "./vouchers.ts";

describe("percent", () => {
  it("is read and written in hundredths", () => {
    for (const [text, hundredths] of [
      ["25", 2500],
      ["12.5", 1250],
      ["12,5 %", 1250],
      ["33.33%", 3333],
      ["0.01", 1],
      ["100", 10000],
    ] as const) {
      expect(parsePercent(text)).toBe(hundredths);
    }
    for (const text of ["", "0", "100.01", "-5", "a", "1.234", "1e2"]) {
      expect(parsePercent(text)).toBeUndefined();
    }
    expect([1250, 2500, 3333, 1].map(percentText)).toEqual(["12.5%", "25%", "33.33%", "0.01%"]);
  });
});

describe("offText and forHowLong", () => {
  it("say what somebody pays less, and for how long", () => {
    const amount = { units: 400n, currency: "EUR", decimals: 2 };
    expect(offText(create(VoucherSchema, { kind: VoucherKind.PERCENT, percent: 2500 }))).toBe(
      "25% off",
    );
    expect(offText(create(VoucherSchema, { kind: VoucherKind.AMOUNT, amount }))).toBe("€4.00 off");
    expect(offText(create(VoucherSchema, { kind: VoucherKind.NO_FEE }))).toMatch(/^No fee/);
    expect(forHowLong(0, Period.MONTH)).toBe("for as long as they have it");
    expect(forHowLong(1, Period.MONTH)).toBe("for one more month");
    expect(forHowLong(2, Period.YEAR)).toBe("for 2 more years");
    expect(forHowLong(2, Period.TWO_YEARS)).toBe("for 2 more periods");
    expect(forHowLong(1, Period.ONCE)).toBe("once");
  });
});

describe("isOver", () => {
  it("is a voucher that nobody can use any more", () => {
    const now = new Date("2027-03-10T12:00:00Z");
    const at = (day: string) => timestampFromMs(Date.parse(`${day}T00:00:00Z`));
    const over = (v: Parameters<typeof create<typeof VoucherSchema>>[1]) =>
      isOver(create(VoucherSchema, v), now);
    expect(over({})).toBe(false);
    expect(over({ uses: 5 })).toBe(false);
    expect(over({ uses: 5, mostUses: 5 })).toBe(true);
    expect(over({ holdsTo: at("2027-03-10") })).toBe(false);
    expect(over({ holdsTo: at("2027-03-09") })).toBe(true);
    expect(over({ stoppedAt: at("2027-03-01") })).toBe(true);
  });
});
