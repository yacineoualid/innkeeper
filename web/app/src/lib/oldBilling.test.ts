// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import {
  OldChoiceKind,
  OldProductAnswerSchema,
  OldReason,
  OldThingKind,
  OldWord,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  choicesFor,
  oldAmount,
  oldDifference,
  oldMinus,
  oldReasons,
  oldThings,
  oldWords,
  productAnswer,
  productValue,
} from "./oldBilling.ts";

describe("amounts of another program", () => {
  it("are written with their currency, and without rounding", () => {
    expect(oldAmount("1234.50", "EUR", "en")).toBe("€1,234.50");
    expect(oldAmount("9007199254740993.07", "USD", "en")).toBe("$9,007,199,254,740,993.07");
    expect(oldAmount("-0.05", "EUR", "en")).toBe("-€0.05");
    expect(oldAmount("", "EUR")).toBe("");
    expect(oldAmount("12.00", "€uro")).toBe("12.00 €uro");
    expect(oldAmount("12.00", "")).toBe("12.00");
  });

  it("have a plus before what is more", () => {
    expect(oldDifference("3.00", "EUR", "en")).toBe("+€3.00");
    expect(oldDifference("-3.00", "EUR", "en")).toBe("-€3.00");
    expect(oldDifference("0.00", "EUR", "en")).toBe("€0.00");
  });

  it("are taken from each other to the cent", () => {
    expect(oldMinus("0.30", "0.10")).toBe("0.20");
    expect(oldMinus("0.10", "0.30")).toBe("-0.20");
    expect(oldMinus("9007199254740993.07", "0.08")).toBe("9007199254740992.99");
    expect(oldMinus("-1.00", "-1.00")).toBe("0.00");
    expect(oldMinus("1.2345", "1")).toBe("0.2345");
    expect(oldMinus("2", "1.5")).toBe("0.50");
  });
});

describe("words", () => {
  it("are there for all that there is", () => {
    for (const [values, words] of [
      [OldWord, oldWords],
      [OldReason, oldReasons],
      [OldThingKind, oldThings],
    ] as const) {
      const numbers = Object.values(values).filter((v) => typeof v === "number" && v > 0);
      for (const n of numbers)
        expect(
          JSON.stringify((words as Record<number, unknown>)[n as number]).length,
        ).toBeGreaterThan(5);
    }
  });
});

describe("what a product becomes", () => {
  it("is the same after a choice", () => {
    for (const value of ["planId:a", "productId:b", "resellerPlanId:c", "other", "behind", ""]) {
      expect(productValue(create(OldProductAnswerSchema, { answer: productAnswer(value) }))).toBe(
        value,
      );
    }
    expect(productValue(undefined)).toBe("");
  });

  it("depends on what it is", () => {
    const here = [
      { id: "1", name: "Small", kind: OldChoiceKind.PLAN },
      { id: "2", name: "Resellers", kind: OldChoiceKind.RESELLER_PLAN },
      { id: "3", name: "Help", kind: OldChoiceKind.PRODUCT },
      { id: "4", name: "Hosting S", kind: OldChoiceKind.HOSTING },
      { id: "5", name: "Reselling S", kind: OldChoiceKind.RESELLING },
    ];
    const names = (p: { hosting: boolean; forResellers: boolean }) => {
      const c = choicesFor(p, here);
      return [...c.plans, ...c.resellerPlans, ...c.products].map((x) => x.name);
    };
    expect(names({ hosting: true, forResellers: false })).toEqual(["Small", "Hosting S"]);
    expect(names({ hosting: true, forResellers: true })).toEqual(["Resellers", "Reselling S"]);
    expect(names({ hosting: false, forResellers: false })).toEqual(["Help"]);
  });
});
