// SPDX-License-Identifier: AGPL-3.0-only

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { timestampDate } from "@bufbuild/protobuf/wkt";
import { type CurrencyNumbers, LeavingWay, type Money, type SupportMonth } from "@innkeeper/api";
import { decimalText } from "./money.ts";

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

/** A time for people, such as "20 minutes", "5 hours" or "3 days". */
export function withinText(seconds: number): string {
  const [n, unit] =
    seconds < 90 * 60
      ? [Math.max(Math.round(seconds / 60), 1), "minute"]
      : seconds < 48 * 3600
        ? [Math.round(seconds / 3600), "hour"]
        : [Math.round(seconds / 86_400), "day"];
  return `${n} ${unit}${n === 1 ? "" : "s"}`;
}

/** Whether people here write 1,5 for one and a half. Their spreadsheets read numbers so, too. */
export const writesComma = (locale?: string) =>
  new Intl.NumberFormat(locale).formatToParts(1.5).some((p) => p.value === ",");

/**
 * Rows as a file that spreadsheets read, as the files for the bookkeeper: where people write 1,5, a
 * semicolon stands between the cells.
 */
export function csvOf(rows: readonly (readonly string[])[], comma = writesComma()): Uint8Array {
  const cell = (s: string) => {
    const text = comma && /^-?\d+\.\d+$/.test(s) ? s.replace(".", ",") : s;
    return /[",;\r\n]/.test(text) && !/^-?\d+,\d+$/.test(text)
      ? `"${text.replaceAll('"', '""')}"`
      : text;
  };
  const lines = rows.map((r) => `${r.map(cell).join(comma ? ";" : ",")}\r\n`);
  return new TextEncoder().encode(lines.join(""));
}

/** A month in a file, such as "2027-01". */
export const monthKey = (ts: Timestamp | undefined) =>
  ts ? timestampDate(ts).toISOString().slice(0, 7) : "";

const amount = (m: Money | undefined) => (m ? decimalText(m.units, m.decimals ?? 2) : "");

/** The months of the business for a spreadsheet. What is not known is empty. */
export function salesTable(all: readonly CurrencyNumbers[]): string[][] {
  return [
    [
      "month",
      "currency",
      "each_month",
      "customers",
      "new",
      "back",
      "more",
      "less",
      "left",
      "customers_new",
      "customers_back",
      "customers_left",
      "billed",
      "credited",
      "received",
      "returned",
      "fees",
    ],
    ...all.flatMap((c) =>
      c.months.map((m) => [
        monthKey(m.month),
        c.currency,
        amount(m.monthly),
        m.monthly ? String(m.customers) : "",
        amount(m.change?.fromNew),
        amount(m.change?.fromBack),
        amount(m.change?.fromMore),
        amount(m.change?.fromLess),
        amount(m.change?.fromLeft),
        ...[m.change?.customersNew, m.change?.customersBack, m.change?.customersLeft].map((n) =>
          n === undefined ? "" : String(n),
        ),
        amount(m.billed),
        amount(m.credited),
        amount(m.received),
        amount(m.returned),
        amount(m.fees),
      ]),
    ),
  ];
}

const supportColumns = [
  ["asked", "asked"],
  ["by_email", "byEmail"],
  ["trouble", "trouble"],
  ["billing", "billing"],
  ["other", "other"],
  ["written", "written"],
  ["answered", "answered"],
  ["waiting", "waiting"],
  ["half_answered_seconds", "halfAnswered"],
  ["most_answered_seconds", "mostAnswered"],
  ["half_done_seconds", "halfDone"],
  ["helped", "helped"],
  ["not_helped", "notHelped"],
  ["drafts_as_they_were", "draftsAsTheyWere"],
  ["drafts_changed_a_little", "draftsChangedALittle"],
  ["drafts_changed_a_lot", "draftsChangedALot"],
  ["drafts_not_used", "draftsNotUsed"],
] as const;

/** The months of the support desk for a spreadsheet. */
export function supportTable(months: readonly SupportMonth[]): string[][] {
  return [
    ["month", ...supportColumns.map(([name]) => name)],
    ...months.map((m) => [monthKey(m.month), ...supportColumns.map(([, of]) => String(m[of]))]),
  ];
}

/** The last twelve months as one: how many customers there were at first, and who left since. */
export function yearOf(numbers: CurrencyNumbers) {
  const changes = numbers.months.flatMap((m) => (m.change ? [m.change] : []));
  return {
    before: changes[0]?.customersBefore ?? 0,
    came: changes.reduce((n, c) => n + c.customersNew + c.customersBack, 0),
    left: changes.reduce((n, c) => n + c.customersLeft, 0),
  };
}
