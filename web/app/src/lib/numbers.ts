// SPDX-License-Identifier: AGPL-3.0-only

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { timestampDate } from "@bufbuild/protobuf/wkt";
import {
  type CurrencyNumbers,
  type IncomeChange,
  type IncomeMonth,
  LeavingWay,
  type Money,
  type SupportMonth,
} from "@innkeeper/api";
import { inWords } from "./format.ts";
import { decimalText, moneyText } from "./money.ts";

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

/** A month in a sentence of this year, such as "December", and with its year if that is another one. */
export function monthName(ts: Timestamp | undefined, now = new Date()): string {
  if (!ts) return "";
  const at = timestampDate(ts);
  return at.getUTCFullYear() === now.getUTCFullYear() ? longMonth.format(at) : inFull.format(at);
}
const longMonth = new Intl.DateTimeFormat(undefined, { month: "long", timeZone: "UTC" });

/** The same money with a sign, such as "+€240.00". */
export const signedText = (m: Money): string => (m.units > 0n ? `+${moneyText(m)}` : moneyText(m));

const less = (a: Money, b: Money): Money => ({ ...a, units: a.units - b.units });

/** How much more or less comes in now than at the end of a month, in words. */
function against(now: Money, m: IncomeMonth, which: string): string {
  const by = m.monthly ? less(now, m.monthly) : undefined;
  if (!by) return "";
  if (by.units === 0n) return `the same as at the end of ${which}`;
  const size = moneyText({ ...by, units: by.units < 0n ? -by.units : by.units });
  return `${size} ${by.units > 0n ? "more" : "less"} than at the end of ${which}`;
}

/** What comes in now beside the month before, and beside the first one that is known. */
export function sinceThen(c: CurrencyNumbers, now = new Date()): string {
  const monthly = c.monthly;
  const known = c.months.slice(0, -1).filter((m) => m.monthly);
  const last = known.at(-1);
  const first = known[0];
  if (!monthly || !last) return "";
  const parts = [against(monthly, last, monthName(last.month, now))];
  if (first && first !== last) parts.push(against(monthly, first, monthName(first.month, now)));
  const text = parts.join(", and ");
  return `${text.charAt(0).toUpperCase()}${text.slice(1)}`;
}

const nothingIn = (c: IncomeChange) =>
  [c.fromNew, c.fromBack, c.fromMore, c.fromLess, c.fromLeft].every(isNothing) &&
  c.customersNew + c.customersBack + c.customersLeft === 0;

/** The last month in which anything changed. This one has often only begun. */
export const lastChanged = (c: CurrencyNumbers): IncomeMonth | undefined =>
  c.months.findLast((m) => m.change && !nothingIn(m.change));

/** How it goes, in a sentence or two: whether it grows, who came and who left. */
export function howItGoes(c: CurrencyNumbers, now = new Date()): string {
  const m = lastChanged(c);
  if (!m?.change) return "";
  const { customersNew, customersBack, customersLeft } = m.change;
  const first = c.months.find((x) => x.monthly)?.monthly;
  const by = first && c.monthly ? c.monthly.units - first.units : 0n;
  const goes = by > 0n ? "It grows. " : by < 0n ? "It gets less. " : "";
  const came = customersNew + customersBack;
  const left = customersLeft === 0 ? "nobody left" : `${inWords(customersLeft).toLowerCase()} left`;
  return `${goes}${came === 0 ? "Nobody" : inWords(came)} came in ${monthName(m.month, now)}, and ${left}.`;
}

/** What is billed in the next twelve months, and when the most of it. */
export function toComeOf(c: CurrencyNumbers) {
  const known = c.toCome.filter((m) => m.net);
  const first = known[0]?.net;
  if (!first) return undefined;
  const all = { ...first, units: known.reduce((n, m) => n + (m.net?.units ?? 0n), 0n) };
  const most = known.reduce((a, b) => ((b.net?.units ?? 0n) > (a.net?.units ?? 0n) ? b : a));
  // Most of it in one month means that many pay for a year then.
  const stands = (most.net?.units ?? 0n) * BigInt(known.length) > all.units + all.units / 4n;
  return { all, most: stands ? most : undefined };
}
