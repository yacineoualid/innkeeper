// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { type Timestamp, timestampFromMs } from "@bufbuild/protobuf/wkt";
import {
  BalanceSchema,
  Behind,
  BillAheadSchema,
  BillBehindSchema,
  InvoiceKind,
  InvoiceSchema,
  InvoiceState,
  WaySchema,
} from "@innkeeper/api";
import { expect, it } from "vitest";
import { moneyText } from "./money.ts";
import {
  aheadFor,
  aheadText,
  lookOf,
  owes,
  runsOut,
  stepsOf,
  sumOf,
  whatFor,
  whyLate,
  yearsOf,
} from "./ownBills.ts";

const euro = (cents: number) => ({ units: BigInt(cents), currency: "EUR", decimals: 2 });
const dollar = (cents: number) => ({ units: BigInt(cents), currency: "USD", decimals: 2 });
const on = (year: number, month: number, day: number): Timestamp =>
  timestampFromMs(Date.UTC(year, month - 1, day));
const now = new Date("2026-12-31T10:00:00Z");
const bill = (year: number, cents: number, kind = InvoiceKind.INVOICE) =>
  create(InvoiceSchema, { issuedOn: on(year, 3, 1), gross: euro(cents), kind });

it("knows the years of the bills, the newest first", () => {
  expect(yearsOf([bill(2025, 1), bill(2026, 1), bill(2025, 1)])).toEqual([2026, 2025]);
  expect(yearsOf([])).toEqual([]);
});

it("adds up a year, less what was taken back, each currency for itself", () => {
  const year = [bill(2026, 1200), bill(2026, 2690), bill(2026, 500, InvoiceKind.CREDIT_NOTE)];
  const sum = (all: typeof year) => sumOf(all).map((m) => moneyText(m));
  expect(sum(year)).toEqual(["€33.90"]);
  expect(sum([...year, create(InvoiceSchema, { gross: dollar(1000) })])).toEqual([
    "€33.90",
    "$10.00",
  ]);
  expect(sum([])).toEqual([]);
});

it("says what a bill is for", () => {
  const of = (what: string[], lines = what.length) =>
    whatFor(create(InvoiceSchema, { what, lines }));
  expect(of(["Medium (tulips)"])).toBe("Medium (tulips)");
  expect(of(["Medium (tulips)", "The domain a.example"])).toBe(
    "Medium (tulips) and the domain a.example",
  );
  expect(of(["The domain a.example", "The domain b.example", "Room"], 5)).toBe(
    "The domain a.example, and four more",
  );
  expect(
    whatFor(create(InvoiceSchema, { kind: InvoiceKind.CREDIT_NOTE, correctsNumber: "INV-1" })),
  ).toBe("Takes back a part of INV-1");
});

it("says how it stands with a bill", () => {
  const of = (state: InvoiceState, more = {}) =>
    lookOf(create(InvoiceSchema, { state, ...more }))?.label;
  expect(of(InvoiceState.SETTLED)).toBe("Paid");
  expect(of(InvoiceState.OVERDUE)).toBe("Late");
  expect(of(InvoiceState.OPEN)).toBe("Open");
  expect(of(InvoiceState.OPEN, { dueOn: on(2027, 1, 15) })).toMatch(/^By .*15$/);
  // A credit note settled it, and nobody paid.
  expect(of(InvoiceState.SETTLED, { credited: euro(1200) })).toBe("Settled");
  expect(of(InvoiceState.OPEN, { movingSince: on(2026, 12, 30) })).toBe("On its way");
});

it("says of what comes for how long it is, and when it is paid", () => {
  const b = create(BillAheadSchema, {
    billOn: on(2027, 1, 1),
    dueOn: on(2027, 1, 15),
    lines: [{ description: "The domain a.example", from: on(2027, 1, 15), to: on(2027, 2, 14) }],
    gross: euro(1200),
    taken: true,
  });
  expect(aheadFor(b)).toBe("the domain a.example");
  expect(aheadText(b)).toMatch(
    /^For the domain a\.example, from .*15 to .*14\. It comes on .*1, and is taken on .*15\.$/,
  );
  expect(aheadText({ ...b, taken: false })).toMatch(/to be paid by .*15\.$/);
});

it("says why a bill is late, and nothing that is not known", () => {
  const visa = create(WaySchema, { kind: "card", brand: "visa", last4: "4242" });
  const late = (more = {}) => create(BillBehindSchema, { owed: euro(1200), ...more });
  expect(whyLate(late(), visa)).toBe("It may have slipped through.");
  expect(whyLate(late({ refused: true }), visa)).toBe(
    "Your bank did not let us take it from your Visa card ending in 4242.",
  );
  expect(whyLate(late({ refused: true, tryOn: on(2027, 1, 4) }), undefined)).toMatch(
    /^Your bank did not let us take it\. We try once more on .*4\.$/,
  );
  expect(whyLate(late({ waits: Behind.MOVING }), visa)).toMatch(/^Your payment is on its way\./);
  expect(whyLate(late({ waits: Behind.DISPUTED }), visa)).toMatch(/^Your bank looks at a payment/);
  expect(whyLate(late({ waits: Behind.MORE_TIME, moreUntil: on(2027, 1, 20) }), visa)).toMatch(
    /^You have more time, until .*20\.$/,
  );
});

it("says what follows on which day, and nothing of what waits", () => {
  const all = {
    owed: euro(1200),
    refused: true,
    tryOn: on(2027, 1, 4),
    projects: ["tulips", "daisies"],
    stopsOn: on(2027, 1, 11),
    endsOn: on(2027, 2, 25),
  };
  expect(stepsOf(create(BillBehindSchema, all)).map((s) => s.says)).toEqual([
    "We try to take it once more, and write to you",
    "tulips and daisies stand still. Visitors see that, and nothing is deleted",
    "It ends. Until then, one payment brings all of it back",
  ]);
  expect(stepsOf(create(BillBehindSchema, { ...all, waits: Behind.MOVING }))).toEqual([]);
  expect(stepsOf(create(BillBehindSchema, { owed: euro(1200) }))).toEqual([]);
});

it("sees that a card runs out before it is needed", () => {
  const card = (endsMonth: number, endsYear: number) =>
    create(WaySchema, { kind: "card", endsMonth, endsYear });
  const due = (at: Timestamp) => create(BillAheadSchema, { dueOn: at });
  // A card is good until the last day of its month.
  expect(runsOut(card(1, 2027), due(on(2027, 1, 31)), now)).toBe(false);
  expect(runsOut(card(12, 2026), due(on(2027, 1, 1)), now)).toBe(true);
  expect(runsOut(card(12, 2026), undefined, now)).toBe(false);
  expect(runsOut(card(11, 2026), undefined, now)).toBe(true);
  // An account has no end.
  expect(runsOut(create(WaySchema, { kind: "sepa_debit" }), due(on(2027, 1, 1)), now)).toBe(false);
  expect(runsOut(undefined, undefined, now)).toBe(false);
});

it("says what somebody owes, and what they have", () => {
  const owed = (o: number, credit = 0) =>
    create(BalanceSchema, { owed: euro(o), credit: euro(credit) });
  expect(owes([])).toBe("You owe nothing.");
  expect(owes([owed(0)])).toBe("You owe nothing.");
  expect(owes([owed(1200)])).toBe("You owe €12.00.");
  expect(owes([owed(0, 300)])).toBe("You have €3.00 of credit.");
});
