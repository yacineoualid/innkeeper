// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import {
  type Balance,
  Behind,
  type BillAhead,
  type BillBehind,
  type Invoice,
  InvoiceKind,
  InvoiceState,
  type Money,
  type Way,
} from "@innkeeper/api";
import { calendarDay, some } from "./format.ts";
import { moneyText } from "./money.ts";
import { wayName } from "./ways.ts";

/** The years of which there are bills, the newest first. */
export const yearsOf = (all: readonly Invoice[]): number[] =>
  [...new Set(all.flatMap((i) => (i.issuedOn ? [yearOf(i)] : [])))].sort((a, b) => b - a);

export const yearOf = (i: Pick<Invoice, "issuedOn">) =>
  i.issuedOn ? timestampDate(i.issuedOn).getUTCFullYear() : 0;

/** What was billed, less what was taken back, for each currency. */
export function sumOf(all: readonly Invoice[]): Money[] {
  const sums = new Map<string, Money>();
  for (const { kind, gross } of all) {
    if (!gross) continue;
    const was = sums.get(gross.currency) ?? { ...gross, units: 0n };
    const units = kind === InvoiceKind.CREDIT_NOTE ? -gross.units : gross.units;
    sums.set(gross.currency, { ...was, units: was.units + units });
  }
  return [...sums.values()];
}

/** What stands on a bill, within a sentence. */
const within = (text: string) => text.replace(/^The /, "the ");

/** What a bill is for, in a few words. */
export function whatFor(i: Pick<Invoice, "kind" | "what" | "lines" | "correctsNumber">): string {
  if (i.kind === InvoiceKind.CREDIT_NOTE) return `Takes back a part of ${i.correctsNumber}`;
  const [first = "", ...others] = i.what;
  return some([first, ...others.map(within)], i.lines);
}

/** What is billed, below zero for what takes something back. */
export function signedGross(i: Pick<Invoice, "kind" | "gross">): string {
  if (!i.gross) return "";
  const back = i.kind === InvoiceKind.CREDIT_NOTE;
  return moneyText(back ? { ...i.gross, units: -i.gross.units } : i.gross);
}

export type BillLook = { label: string; tone: "good" | "bad" | "wait" };

/** How a bill stands, in one word. */
export function lookOf(i: Invoice): BillLook | undefined {
  if (i.kind === InvoiceKind.CREDIT_NOTE) return undefined;
  if (i.movingSince) return { label: "On its way", tone: "wait" };
  switch (i.state) {
    case InvoiceState.SETTLED:
      // It may be that a credit note settled it, and that nobody paid.
      return { label: i.credited ? "Settled" : "Paid", tone: "good" };
    case InvoiceState.OVERDUE:
      return { label: "Late", tone: "bad" };
    case InvoiceState.OPEN:
      return { label: i.dueOn ? `By ${calendarDay(i.dueOn)}` : "Open", tone: "wait" };
    default:
      return undefined;
  }
}

/** How somebody stands, in a sentence for each currency. */
export function owes(balances: readonly Balance[]): string {
  const all = balances.map(({ owed, credit }) => {
    const debt = owed && owed.units > 0n ? `You owe ${moneyText(owed)}.` : "";
    const has = credit && credit.units > 0n ? `You have ${moneyText(credit)} of credit.` : "";
    return [debt, has].filter(Boolean).join(" ");
  });
  return all.filter(Boolean).join(" ") || "You owe nothing.";
}

/** The periods of a coming bill, if all of its lines have the same. */
function periodOf(b: BillAhead): string {
  const all = new Set(
    b.lines.map((l) => (l.from && l.to ? `${calendarDay(l.from)} to ${calendarDay(l.to)}` : "")),
  );
  const [only = ""] = all;
  return all.size === 1 && only ? `, from ${only}` : "";
}

export const aheadFor = (b: BillAhead) => some(b.lines.map((l) => within(l.description)));

/** What the next bill is for, when it comes, and when it is taken. */
export function aheadText(b: BillAhead): string {
  const comes = b.billOn ? `It comes on ${calendarDay(b.billOn)}` : "";
  const due = b.dueOn && calendarDay(b.dueOn);
  const then = !due ? "" : b.taken ? `, and is taken on ${due}` : `, to be paid by ${due}`;
  return `For ${aheadFor(b)}${periodOf(b)}. ${comes}${then}.`;
}

/** Why a late bill is a question, in a sentence or two. */
export function whyLate(b: BillBehind, way?: Way): string {
  switch (b.waits) {
    case Behind.MOVING:
      return "Your payment is on its way. It can take some days, and you need not do anything.";
    case Behind.DISPUTED:
      return "Your bank looks at a payment for it. Until it is done, nothing happens.";
    case Behind.MORE_TIME:
      return `You have more time${b.moreUntil ? `, until ${calendarDay(b.moreUntil)}` : ""}.`;
  }
  const refused = b.refused
    ? `Your bank did not let us take it${way ? ` from your ${wayName(way)}` : ""}.`
    : "";
  const again = b.tryOn ? `We try once more on ${calendarDay(b.tryOn)}.` : "";
  return [refused, again].filter(Boolean).join(" ") || "It may have slipped through.";
}

/** What comes on which day if a late bill stays unpaid. */
export function stepsOf(b: BillBehind): { on: string; says: string }[] {
  if (b.waits !== Behind.UNSPECIFIED && b.waits !== Behind.MORE_TIME) return [];
  const what = b.projects.length > 0 ? some(b.projects) : "What it is for";
  const verb = b.projects.length > 1 ? "stand" : "stands";
  return [
    b.tryOn && { at: b.tryOn, says: "We try to take it once more, and write to you" },
    b.stoppedOn && { at: b.stoppedOn, says: `${what} ${verb} still since then` },
    b.stopsOn && {
      at: b.stopsOn,
      says: `${what} ${verb} still. Visitors see that, and nothing is deleted`,
    },
    b.endedOn && { at: b.endedOn, says: "It has ended" },
    b.endsOn && { at: b.endsOn, says: "It ends. Until then, one payment brings all of it back" },
  ]
    .filter((s) => !!s)
    .map((s) => ({ on: calendarDay(s.at), says: s.says }));
}

/** Whether a card ends before a coming bill is taken from it, or has ended. */
export function runsOut(way: Way | undefined, next: BillAhead | undefined, now = new Date()) {
  if (!way?.endsMonth || !way.endsYear) return false;
  // It is good until the last day of its month.
  const after = Date.UTC(way.endsYear, way.endsMonth, 1);
  const then = next?.dueOn ? timestampDate(next.dueOn).getTime() : now.getTime();
  return after <= Math.max(then, now.getTime());
}
