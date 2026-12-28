// SPDX-License-Identifier: AGPL-3.0-only

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { timestampDate } from "@bufbuild/protobuf/wkt";
import { type CurrencyNumbers, LeavingWay, type Money } from "@innkeeper/api";

const inFull = new Intl.DateTimeFormat(undefined, {
  month: "long",
  year: "numeric",
  timeZone: "UTC",
});
const short = new Intl.DateTimeFormat(undefined, { month: "short", timeZone: "UTC" });

/** A month for people, such as "December 2026". */
export const monthText = (ts: Timestamp | undefined) =>
  ts ? inFull.format(timestampDate(ts)) : "";

/** A month on the axis of a chart, such as "Dec". */
export const monthShort = (ts: Timestamp | undefined) =>
  ts ? short.format(timestampDate(ts)) : "";

/** How customers left, for the table. */
export const leavingWays: Record<LeavingWay, string> = {
  [LeavingWay.UNSPECIFIED]: "Has only things without a price now",
  [LeavingWay.CANCELLED]: "Cancelled",
  [LeavingWay.WITHDRAWN]: "Withdrew from the contract",
  [LeavingWay.UNPAID]: "Did not pay",
  [LeavingWay.HOST]: "You ended it",
  [LeavingWay.STOLEN]: "Paid with a stolen card",
  [LeavingWay.GONE]: "Their domain is not here any more",
};

/** How late bills are, from the first day on that they have in common. */
export function lateText(from: number): string {
  if (from === 0) return "Not due yet";
  return from > 90 ? "More than 90 days late" : `${from} to ${from + 29} days late`;
}

/** Part of whole as a percentage, such as "12%", or a dash if there is no whole. */
export function shareText(part: number, whole: number): string {
  if (whole <= 0) return "–";
  const share = part / whole;
  return new Intl.NumberFormat(undefined, {
    style: "percent",
    maximumFractionDigits: share > 0 && share < 0.1 ? 1 : 0,
  }).format(share);
}

export const isNothing = (m: Money | undefined) => !m || m.units === 0n;

/** The last twelve months as one: how many customers there were at first, and who left since. */
export function yearOf(numbers: CurrencyNumbers) {
  const changes = numbers.months.flatMap((m) => (m.change ? [m.change] : []));
  return {
    before: changes[0]?.customersBefore ?? 0,
    came: changes.reduce((n, c) => n + c.customersNew + c.customersBack, 0),
    left: changes.reduce((n, c) => n + c.customersLeft, 0),
  };
}
