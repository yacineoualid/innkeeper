// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import {
  type CountInvoicesResponse,
  type Invoice,
  InvoiceKind,
  InvoiceState,
  type LateBill,
  type LateRules,
  LateStep,
  LateWait,
  type OwedSum,
} from "@innkeeper/api";
import type { TimelineStep } from "@innkeeper/ui";
import { daysSince, letterName } from "./billing.ts";
import { calendarDay, capital, sentence } from "./format.ts";
import { moneyText } from "./money.ts";

/** How late a bill is, such as "6 days late". */
export function lateBy(dueOn: Timestamp | undefined, now = new Date()): string {
  const days = dueOn ? daysSince(timestampDate(dueOn), now) : 0;
  return days <= 1 ? "1 day late" : `${days} days late`;
}

export type Standing = { text: string; tone: "bad" | "yours" | "quiet" };

/** How a bill stands, for those who wrote it, in a few words. */
export function standing(i: Invoice, now = new Date()): Standing {
  const quiet = (text: string): Standing => ({ text, tone: "quiet" });
  if (i.state === InvoiceState.DRAFT) return { text: "Not sent yet", tone: "yours" };
  if (i.kind === InvoiceKind.CREDIT_NOTE) return quiet("A credit note");
  if (i.movingSince) return quiet("On its way");
  switch (i.state) {
    case InvoiceState.OVERDUE:
      return { text: lateBy(i.dueOn, now), tone: "bad" };
    case InvoiceState.OPEN:
      return quiet(i.dueOn ? `By ${calendarDay(i.dueOn, now)}` : "Open");
    default:
      // It may be that a credit note settled it, and that nobody paid.
      return quiet(i.credited ? "Settled" : "Paid");
  }
}

/** What is owed in all, a sentence for each currency: two are never added up. */
export function owedText(all: readonly OwedSum[]): string {
  if (all.length === 0) return "Nobody owes you anything.";
  return all
    .map(({ owed, overdue }) => {
      if (!owed) return "";
      const late = overdue?.units ?? 0n;
      const of =
        late === 0n
          ? "none of it is late"
          : late >= owed.units
            ? "all of it is late"
            : `${overdue && moneyText(overdue)} of it is late`;
      return `${moneyText(owed)} is owed, and ${of}.`;
    })
    .join(" ");
}

/** The parts of the list of bills, with how many are in each. */
export const billParts = [
  { id: "all", label: "All", state: InvoiceState.UNSPECIFIED, n: (c: Counts) => c.all },
  { id: "open", label: "Open", state: InvoiceState.OPEN, n: (c: Counts) => c.open },
  { id: "late", label: "Late", state: InvoiceState.OVERDUE, n: (c: Counts) => c.overdue },
  { id: "drafts", label: "Drafts", state: InvoiceState.DRAFT, n: (c: Counts) => c.drafts },
] as const;

type Counts = Pick<CountInvoicesResponse, "all" | "open" | "overdue" | "drafts">;
export type BillPart = (typeof billParts)[number]["id"];

/** What stands still if a bill stays unpaid, by name. */
function whatStands(b: Pick<LateBill, "projects" | "reseller">): string {
  const reselling = b.reseller ? "what they change as a reseller" : "";
  const [one, two, ...more] = b.projects;
  const projects =
    more.length > 0
      ? `${b.projects.length} projects`
      : two
        ? `the projects ${one} and ${two}`
        : one && `the project ${one}`;
  return [projects, reselling].filter(Boolean).join(" and ");
}

/** A step of a bill that is not paid. Short ones are for a row of a list, where its bill stands beside it. */
function stepName(step: LateStep, b: LateBill, short: boolean, done: boolean): string {
  switch (step) {
    case LateStep.SUSPENDED: {
      if (short) return "Stands still";
      const what = whatStands(b) || "what it is for";
      const many = b.projects.length + (b.reseller ? 1 : 0) > 1;
      return `${capital(what)} ${done ? "was suspended" : many ? "stand still" : "stands still"}`;
    }
    case LateStep.ENDS_LETTER:
      return "They read when it ends";
    case LateStep.ENDED:
      return short ? (done ? "Ended" : "Ends") : done ? "The contract ended" : "The contract ends";
    default:
      return short
        ? capital(letterName(step))
        : done
          ? `The ${letterName(step)} went out`
          : `The ${letterName(step)}`;
  }
}

/**
 * Where a late bill stands on its way: what happened, and all that comes if nobody pays. Nothing comes by itself
 * with letters off.
 */
export function courseOf(b: LateBill, on: boolean, short = false): TimelineStep[] {
  const did = [
    ...b.letters.map((l) => ({ step: l.letter, at: l.sentOn })),
    { step: LateStep.SUSPENDED, at: b.suspendedOn },
    { step: LateStep.ENDED, at: b.endedOn },
  ].filter(({ at }) => at !== undefined);
  const comes = (on ? b.ahead : [])
    .map((a) => ({ step: a.step, at: a.on }))
    // A row has no room for the letter about the end, and says the end itself.
    .filter(({ step }) => !short || step !== LateStep.ENDS_LETTER);
  const waits = b.wait !== LateWait.UNSPECIFIED;
  return [
    ...did.map(({ step, at }) => ({
      id: `did ${step}`,
      state: "done" as const,
      title: stepName(step, b, short, true),
      children: at && calendarDay(at),
    })),
    ...comes.map(({ step, at }, i) => ({
      id: `comes ${step}`,
      state: i === 0 && !waits ? ("next" as const) : ("later" as const),
      title: stepName(step, b, short, false),
      children: at && (short ? calendarDay(at) : `On ${calendarDay(at)}`),
    })),
  ];
}

const waiting: Partial<Record<LateWait, string>> = {
  [LateWait.MOVING]: "The money is on its way.",
  [LateWait.DISPUTED]:
    "Their bank looks at a payment for it. Nothing happens until it has decided.",
  [LateWait.LEFT_OUT]: "Nothing happens: you leave this customer out.",
  [LateWait.OTHER_BILL]:
    "What it is for is suspended for another bill already. Letters about this one begin once that is paid.",
  [LateWait.OLD_BOOKS]:
    "It is time for the next step, but your books may be behind the bank. Say that all transfers are booked.",
  [LateWait.NO_ANSWER]:
    "It is time for the next step, but Stripe has not answered for a day. Somebody may have paid.",
  [LateWait.GONE]:
    "Nothing happens by itself: somebody else looks after them now. What is still to be paid is between you and them.",
  [LateWait.TRANSFER]:
    "It is time for the next step, but a transfer of just this sum waits under Payments. Say first whose it is.",
};

/** Why nothing at all happens for now, not even a letter. */
export const isQuiet = (b: Pick<LateBill, "wait">) =>
  [
    LateWait.MOVING,
    LateWait.DISPUTED,
    LateWait.LEFT_OUT,
    LateWait.OTHER_BILL,
    LateWait.MORE_TIME,
    LateWait.GONE,
  ].includes(b.wait);

/** What one has to know of a late bill besides its days. */
export function notesOn(b: LateBill, on: boolean): string[] {
  const all: string[] = [];
  if (b.endedOn) {
    all.push("If you do not expect the money any more, give the bill up on its page.");
  } else if (b.wait === LateWait.MORE_TIME && b.moreUntil) {
    const why = b.moreWhy ? `: “${sentence(b.moreWhy)}”` : ".";
    all.push(`More time until ${calendarDay(b.moreUntil)}${why}`);
  } else if (waiting[b.wait]) {
    all.push(waiting[b.wait] ?? "");
  } else if (on && b.ahead.length === 0 && !b.suspendedOn) {
    all.push("All letters went out. Nothing more happens by itself: decide what to do.");
  } else if (on && b.small && !b.suspendedOn && whatStands(b)) {
    all.push("It is about a small sum, so nothing is suspended for it.");
  }
  if (b.suspendedOn && !b.endedOn) all.push("It goes on by itself once they have paid.");
  if (b.tries > 0) all.push(tried(b));
  return all;
}

function tried(b: LateBill): string {
  const times = b.tries === 1 ? "once" : b.tries === 2 ? "twice" : `${b.tries} times`;
  const said = b.refusal ? `: ${sentence(b.refusal)}` : ".";
  const again = b.tryOn ? ` Again on ${calendarDay(b.tryOn)}.` : "";
  return `We tried to take it ${times}${said}${again}`;
}

/** How letters go out, in a sentence or three. */
export function rulesText(r: LateRules | undefined): string {
  if (!r?.on)
    return "No letters go out. Nobody hears of it by itself if a bill is not paid in time.";
  const first = r.firstLetterDays === 1 ? "one day" : `${r.firstLetterDays} days`;
  const letters = `The first letter goes out ${first} after a bill was to be paid, and two more follow.`;
  if (r.suspendDays === 0) return `${letters} Nothing is suspended.`;
  const still = `What they did not pay for stands still ${r.suspendDays} days after the first one.`;
  const end =
    r.endDays > 0 ? ` If they do not pay within ${r.endDays} more, the contract ends.` : "";
  return `${letters} ${still}${end}`;
}
