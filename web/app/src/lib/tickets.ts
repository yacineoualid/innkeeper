// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import { type Ticket, TicketState } from "@innkeeper/api";
import type { BadgeTone } from "@innkeeper/ui";
import { inWords } from "./format.ts";
import { clockTime } from "./glance.ts";
import { deskStates } from "./support.ts";

declare module "@tanstack/react-router" {
  interface HistoryState {
    /** The ticket that somebody has just answered: the next one that waits says so, with the way back. */
    sent?: { id: string; subject: string };
  }
}

/** For whom a ticket waits: what a reseller answers does not wait for the staff. */
export function deskState(t: Ticket, staff: boolean): { label: string; tone: BadgeTone } {
  const state = deskStates[t.state];
  if (!staff || t.resellerId === "" || t.state !== TicketState.OPEN) return state;
  return { label: "Waits for the reseller", tone: "neutral" };
}

/** Whose a ticket is, in short. */
export function whoOf(t: Ticket): string {
  if (t.askedBy && t.customerName && t.askedBy !== t.customerName) {
    return `${t.askedBy} of ${t.customerName}`;
  }
  return t.askedBy || t.customerName || t.sender || "Nobody knows who";
}

/** For how long somebody waits, such as "24 min", "5 hours" or "3 days". */
export function waitsFor(since: Timestamp | undefined, now = new Date()): string {
  if (!since) return "";
  const minutes = Math.max(
    1,
    Math.round((now.getTime() - timestampDate(since).getTime()) / 60_000),
  );
  if (minutes < 60) return `${minutes} min`;
  const hours = Math.round(minutes / 60);
  if (hours < 48) return hours === 1 ? "1 hour" : `${hours} hours`;
  return `${Math.round(hours / 24)} days`;
}

/**
 * How many wait, in a sentence. Since when the first one does is said as long as all of them are known: the
 * list begins with those whose site is down, and not with the oldest.
 */
export function howManyWait(
  open: number,
  waiting: readonly Ticket[] | undefined,
  now = new Date(),
): string {
  if (open === 0) return "Nobody waits for you.";
  const all = `${inWords(open)} ${open === 1 ? "waits" : "wait"} for you`;
  const since = (waiting ?? []).flatMap((t) => (t.since ? [timestampDate(t.since).getTime()] : []));
  if (since.length !== open) return `${all}.`;
  const first = new Date(Math.min(...since));
  const today = first.toDateString() === now.toDateString();
  return `${all}, ${open === 1 ? "" : "the first "}since ${today ? clockTime(first) : waitsAgo(first, now)}.`;
}

const waitsAgo = (at: Date, now: Date) => {
  const days = Math.round((now.getTime() - at.getTime()) / 86_400_000);
  return days <= 1
    ? "yesterday"
    : at.toLocaleDateString(undefined, { day: "numeric", month: "long" });
};

/** The next one that waits for somebody who has just answered id: not one that somebody else looks after. */
export const nextOf = (
  waiting: readonly Ticket[],
  id: string,
  { myId, resellerId }: { myId: string | undefined; resellerId: string },
): Ticket | undefined =>
  waiting.find(
    (t) =>
      t.id !== id &&
      t.state === TicketState.OPEN &&
      t.resellerId === resellerId &&
      (t.takenById === "" || t.takenById === myId),
  );
