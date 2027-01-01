// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  CurrencyNumbersSchema,
  ReadSupportNumbersResponseSchema,
  ServerLoadSchema,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  answersText,
  fullest,
  incomeText,
  memoryOf,
  newText,
  nightText,
  owedText,
  wholeText,
} from "./overview.ts";

const month = (m: number) => timestampFromDate(new Date(Date.UTC(2026, m - 1, 1)));
const euro = (units: number) => ({ units: BigInt(units), currency: "EUR", decimals: 2 });
const numbers = (more: MessageInitShape<typeof CurrencyNumbersSchema>) =>
  create(CurrencyNumbersSchema, { currency: "EUR", ...more });

describe("the four numbers", () => {
  it("say what comes in each month, and how that was a month ago", () => {
    const at = (before: number | undefined, now: number) =>
      incomeText(
        numbers({
          monthly: euro(now),
          months: [
            { month: month(10), monthly: euro(1) },
            { month: month(11), monthly: before === undefined ? undefined : euro(before) },
            { month: month(12), monthly: euro(now) },
          ],
        }),
      );
    expect(at(627000, 648000)).toEqual({
      value: "€6,480.00",
      note: "€210.00 more than at the end of November",
    });
    expect(at(658000, 648000).note).toBe("€100.00 less than at the end of November");
    expect(at(648000, 648000).note).toBe("As at the end of November");
    // Nothing was written down at the end of November.
    expect(at(undefined, 648000).note).toBe("€6,479.99 more than at the end of October");
    expect(incomeText(numbers({}))).toEqual({ value: "€0.00", note: "Without tax" });
  });

  it("say who came and who left", () => {
    const at = (customersNew: number, customersBack: number, customersLeft: number) =>
      newText(
        numbers({
          months: [{ month: month(12), change: { customersNew, customersBack, customersLeft } }],
        }),
      );
    expect(at(11, 1, 3)).toEqual({
      label: "New customers in December",
      value: "12",
      note: "Three have left",
    });
    expect(at(0, 0, 1)).toMatchObject({ value: "0", note: "One has left" });
    expect(at(2, 0, 0).note).toBe("Nobody has left");
    expect(newText(numbers({ months: [{ month: month(12) }] })).value).toBe("0");
  });

  it("say what is not paid, and how much of it is late", () => {
    const at = (...owed: [from: number, bills: number, units: number][]) =>
      owedText(
        numbers({
          owed: owed.map(([lateFrom, bills, units]) => ({ lateFrom, bills, owed: euro(units) })),
        }),
      );
    expect(at([0, 3, 9000], [1, 1, 1200], [31, 1, 300])).toEqual({
      value: "€105.00",
      note: "Five bills, of which two are late",
    });
    expect(at([0, 3, 9000], [1, 1, 100]).note).toBe("Four bills, of which one is late");
    expect(at([0, 1, 9000]).note).toBe("One bill, and none is late");
    expect(at([1, 2, 9000]).note).toBe("Two bills, and all are late");
    expect(at([1, 1, 9000]).note).toBe("One bill, and it is late");
    expect(at()).toEqual({ value: "€0.00", note: "All is paid" });
  });

  it("say how soon people have an answer, once there are enough to say so", () => {
    const at = (...months: [answered: number, half: number][]) =>
      answersText(
        create(ReadSupportNumbersResponseSchema, {
          months: months.map(([answered, halfAnswered], i) => ({
            month: month(13 - months.length + i),
            answered,
            halfAnswered,
          })),
          year: {
            answered: months.reduce((n, [a]) => n + a, 0),
            halfAnswered: 7200,
          },
        }),
      );
    expect(at([30, 4200], [40, 4080])).toEqual({
      value: "68 minutes",
      note: "2 minutes sooner than in November",
    });
    expect(at([30, 4080], [40, 7800])?.note).toBe("62 minutes later than in November");
    expect(at([30, 4080], [40, 4090])?.note).toBe("This month, as in November");
    expect(at([40, 4080])?.note).toBe("This month");
    // Of this month, there is too little to say.
    expect(at([30, 4080], [1, 5])).toEqual({ value: "68 minutes", note: "In November" });
    expect(at([3, 4080], [3, 5])).toEqual({
      value: "2 hours",
      note: "In the last twelve months",
    });
    expect(at([1, 4080])).toBeUndefined();
  });
});

describe("the servers", () => {
  it("show the fullest disk, and nothing of what they did not say", () => {
    const load = create(ServerLoadSchema, {
      state: {
        memoryTotal: 100n,
        memoryUsed: 58n,
        disks: [
          { sizeBytes: 100n, usedBytes: 20n },
          { sizeBytes: 1000n, usedBytes: 880n },
          { sizeBytes: 0n, usedBytes: 5n },
        ],
      },
    });
    expect(fullest(load)).toBe(0.88);
    expect(memoryOf(load)).toBe(0.58);
    expect(fullest(create(ServerLoadSchema))).toBe(0);
    expect(memoryOf(create(ServerLoadSchema))).toBe(0);
  });

  it.each([
    [0, 0, "No project is backed up every night yet."],
    [1, 0, "One project is backed up every night, and nothing is wrong."],
    [231, 0, "231 projects are backed up every night, and nothing is wrong."],
    [5, 1, "Five projects are backed up every night. With one, something is wrong."],
    [5, 2, "Five projects are backed up every night. With two, something is wrong."],
  ])("say how the night was: %i, %i", (projects, problems, text) => {
    expect(nightText(projects, problems)).toBe(text);
  });
});

it("leaves out the cents in a picture", () => {
  const { months } = numbers({ months: [{ month: month(12), received: euro(635040) }] });
  expect(wholeText(635040, months)).toBe("€6,350");
  expect(wholeText(5, [])).toBe("5");
});
