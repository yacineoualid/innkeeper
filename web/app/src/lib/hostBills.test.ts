// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import {
  InvoiceKind,
  InvoiceSchema,
  InvoiceState,
  LateBillSchema,
  LateRulesSchema,
  LateStep,
  LateWait,
  OwedSumSchema,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { courseOf, isQuiet, notesOn, owedText, rulesText, standing } from "./hostBills.ts";

const on = (month: number, day: number) => timestampFromMs(Date.UTC(2027, month - 1, day));
const now = new Date(2027, 0, 24, 12);
const euro = (units: bigint, currency = "EUR") => ({ units, currency, decimals: 2 });

describe("standing", () => {
  const of = (more: MessageInitShape<typeof InvoiceSchema>) =>
    standing(create(InvoiceSchema, { kind: InvoiceKind.INVOICE, dueOn: on(1, 18), ...more }), now);
  it("says how late a bill is, and what else there is to know", () => {
    expect(of({ state: InvoiceState.OVERDUE })).toEqual({ text: "6 days late", tone: "bad" });
    expect(of({ state: InvoiceState.OVERDUE, dueOn: on(1, 23) }).text).toBe("1 day late");
    expect(of({ state: InvoiceState.OVERDUE, movingSince: on(1, 20) }).text).toBe("On its way");
    expect(of({ state: InvoiceState.OPEN, dueOn: on(1, 30) }).text).toMatch(/^By .*30/);
    expect(of({ state: InvoiceState.DRAFT })).toEqual({ text: "Not sent yet", tone: "yours" });
    expect(of({ state: InvoiceState.SETTLED }).text).toBe("Paid");
    // Nobody may have paid it.
    expect(of({ state: InvoiceState.SETTLED, credited: true }).text).toBe("Settled");
    expect(of({ state: InvoiceState.SETTLED, kind: InvoiceKind.CREDIT_NOTE }).text).toBe(
      "A credit note",
    );
  });
});

describe("owedText", () => {
  const sum = (owed: bigint, overdue: bigint, currency?: string) =>
    create(OwedSumSchema, { owed: euro(owed, currency), overdue: euro(overdue, currency) });
  it("says it for each currency, and adds up none", () => {
    expect(owedText([])).toBe("Nobody owes you anything.");
    expect(owedText([sum(18600n, 18600n)])).toBe("€186.00 is owed, and all of it is late.");
    expect(owedText([sum(18600n, 1200n), sum(500n, 0n, "USD")])).toBe(
      "€186.00 is owed, and €12.00 of it is late. $5.00 is owed, and none of it is late.",
    );
  });
});

const bill = (more: MessageInitShape<typeof LateBillSchema> = {}) =>
  create(LateBillSchema, {
    dueOn: on(1, 18),
    projects: ["shop"],
    letters: [{ letter: LateStep.FIRST_LETTER, sentOn: on(1, 21) }],
    ahead: [
      { step: LateStep.SECOND_LETTER, on: on(1, 28) },
      { step: LateStep.LAST_LETTER, on: on(2, 3) },
      { step: LateStep.SUSPENDED, on: on(2, 4) },
      { step: LateStep.ENDS_LETTER, on: on(3, 14) },
      { step: LateStep.ENDED, on: on(3, 22) },
    ],
    ...more,
  });
const text = (b: ReturnType<typeof bill>, letters = true, short = false) =>
  courseOf(b, letters, short).map((s) => `${s.state}: ${s.title}`);

describe("courseOf", () => {
  it("has what happened, what is next, and all that comes after that", () => {
    expect(text(bill())).toEqual([
      "done: The first letter went out",
      "next: The second letter",
      "later: The last letter",
      "later: The project shop stands still",
      "later: They read when it ends",
      "later: The contract ends",
    ]);
  });
  it("is short in a row of a list", () => {
    expect(text(bill(), true, true)).toEqual([
      "done: First letter",
      "next: Second letter",
      "later: Last letter",
      "later: Stands still",
      "later: Ends",
    ]);
  });
  it("names several projects, and what a reseller changes", () => {
    const names = (projects: string[], reseller = false) =>
      text(bill({ projects, reseller, ahead: [{ step: LateStep.SUSPENDED, on: on(2, 4) }] }))[1];
    expect(names(["shop", "blog"])).toBe("next: The projects shop and blog stand still");
    expect(names(["a", "b", "c"])).toBe("next: 3 projects stand still");
    expect(names([], true)).toBe("next: What they change as a reseller stands still");
  });
  it("says nothing that will not come", () => {
    expect(text(bill(), false)).toEqual(["done: The first letter went out"]);
    const ended = bill({ suspendedOn: on(2, 4), endedOn: on(3, 22), ahead: [] });
    expect(text(ended).slice(1)).toEqual([
      "done: The project shop was suspended",
      "done: The contract ended",
    ]);
  });
  it("calls nothing the next step while somebody has more time", () => {
    const waits = bill({ wait: LateWait.MORE_TIME, letters: [], moreUntil: on(2, 1) });
    expect(text(waits)[0]).toBe("later: The second letter");
    expect(isQuiet(waits)).toBe(true);
  });
});

describe("notesOn", () => {
  it("says why nothing happens, and what one can do", () => {
    const more = { wait: LateWait.MORE_TIME, moreUntil: on(2, 1), moreWhy: "they called" };
    expect(notesOn(bill(more), true)[0]).toMatch(/^More time until .*1.*: “They called.”$/);
    expect(notesOn(bill({ wait: LateWait.MOVING }), true)).toEqual(["The money is on its way."]);
    expect(notesOn(bill({ ahead: [] }), true)[0]).toMatch(/decide what to do/);
    expect(notesOn(bill({ small: true }), true)[0]).toMatch(/small sum/);
    expect(notesOn(bill({ suspendedOn: on(2, 4) }), true)).toEqual([
      "It goes on by itself once they have paid.",
    ]);
    expect(notesOn(bill(), true)).toEqual([]);
  });
  it("says how often we tried, and when again", () => {
    const b = bill({ tries: 2, refusal: "the card has expired", tryOn: on(1, 29) });
    expect(notesOn(b, true)[0]).toMatch(
      /^We tried to take it twice: The card has expired\. Again on/,
    );
  });
});

describe("rulesText", () => {
  const rules = (more: MessageInitShape<typeof LateRulesSchema>) =>
    rulesText(create(LateRulesSchema, { on: true, firstLetterDays: 3, ...more }));
  it("says what follows after how many days", () => {
    expect(rulesText(undefined)).toMatch(/^No letters go out/);
    expect(rules({})).toMatch(/3 days after .* Nothing is suspended\.$/);
    expect(rules({ suspendDays: 14, endDays: 45 })).toMatch(
      /stands still 14 days after the first one\. If they do not pay within 45 more, the contract ends\.$/,
    );
  });
});
