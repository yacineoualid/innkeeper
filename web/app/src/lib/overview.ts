// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import type {
  CurrencyNumbers,
  Money,
  ReadSupportNumbersResponse,
  ServerLoad,
  SupportMonth,
} from "@innkeeper/api";
import { capital, inWords } from "./format.ts";
import { moneyText } from "./money.ts";
import { withinText } from "./numbers.ts";

/** A number, and what one has to know to read it. */
export interface Said {
  value: string;
  note: string;
}

const month = (at: { month?: { seconds: bigint; nanos: number } } | undefined) =>
  at?.month
    ? timestampDate(at.month as Parameters<typeof timestampDate>[0]).toLocaleDateString(undefined, {
        month: "long",
        timeZone: "UTC",
      })
    : "";

const none = (currency: string): Pick<Money, "units" | "currency" | "decimals"> => ({
  units: 0n,
  currency,
  decimals: 2,
});

/** What customers pay again and again, and how that was a month ago. */
export function incomeText(c: CurrencyNumbers): Said {
  const now = c.monthly ?? none(c.currency);
  // The last one is this month. Of some months, nothing was written down.
  const before = c.months.slice(0, -1).findLast((m) => m.monthly);
  if (!before?.monthly) return { value: moneyText(now), note: "Without tax" };
  const more = now.units - before.monthly.units;
  const by = moneyText({ ...now, units: more < 0n ? -more : more });
  return {
    value: moneyText(now),
    note:
      more === 0n
        ? `As at the end of ${month(before)}`
        : `${by} ${more > 0n ? "more" : "less"} than at the end of ${month(before)}`,
  };
}

/** Who came this month, and who left. */
export function newText(c: CurrencyNumbers): Said & { label: string } {
  const now = c.months.at(-1);
  const change = now?.change;
  const came = (change?.customersNew ?? 0) + (change?.customersBack ?? 0);
  const left = change?.customersLeft ?? 0;
  return {
    label: `New customers in ${month(now)}`,
    value: came.toLocaleString(),
    note:
      left === 0 ? "Nobody has left" : left === 1 ? "One has left" : `${inWords(left)} have left`,
  };
}

/** What is owed, and how much of that is late. */
export function owedText(c: CurrencyNumbers): Said {
  const units = c.owed.reduce((n, o) => n + (o.owed?.units ?? 0n), 0n);
  const bills = c.owed.reduce((n, o) => n + o.bills, 0);
  const late = c.owed.filter((o) => o.lateFrom > 0).reduce((n, o) => n + o.bills, 0);
  const how = bills === 1 ? "One bill" : `${inWords(bills)} bills`;
  return {
    value: moneyText({ ...(c.owed.find((o) => o.owed)?.owed ?? none(c.currency)), units }),
    note:
      bills === 0
        ? "All is paid"
        : late === 0
          ? `${how}, and none is late`
          : late === bills
            ? `${how}, ${bills === 1 ? "and it is" : "and all are"} late`
            : `${how}, of which ${inWords(late).toLowerCase()} ${late === 1 ? "is" : "are"} late`,
  };
}

/** So many answers it takes until a number about them says something. */
const enough = 5;

/** How soon half of those who asked had a first answer. Nothing if there were too few to say so. */
export function answersText(r: ReadSupportNumbersResponse): Said | undefined {
  const told = r.months.filter((m) => m.answered >= enough);
  const now = told.at(-1);
  if (!now) {
    const all: SupportMonth | undefined = r.year;
    return all && all.answered >= enough
      ? { value: withinText(all.halfAnswered), note: "In the last twelve months" }
      : undefined;
  }
  const before = told.at(-2);
  const inMonth = now === r.months.at(-1) ? "This month" : `In ${month(now)}`;
  if (!before) return { value: withinText(now.halfAnswered), note: inMonth };
  const sooner = before.halfAnswered - now.halfAnswered;
  return {
    value: withinText(now.halfAnswered),
    note:
      Math.abs(sooner) < 60
        ? `${inMonth}, as in ${month(before)}`
        : `${withinText(Math.abs(sooner))} ${sooner > 0 ? "sooner" : "later"} than in ${month(before)}`,
  };
}

/** An amount without its cents, as in a picture there is no room for them. */
export function wholeText(units: number, months: CurrencyNumbers["months"]): string {
  const one = months.find((m) => m.received)?.received;
  if (!one) return String(units);
  return (units / 10 ** (one.decimals || 2)).toLocaleString(undefined, {
    style: "currency",
    currency: one.currency,
    maximumFractionDigits: 0,
  });
}

/** How full the fullest disk is, from 0 to 1. */
export const fullest = (l: ServerLoad) =>
  Math.max(
    0,
    ...(l.state?.disks ?? []).map((d) =>
      d.sizeBytes > 0n ? Number(d.usedBytes) / Number(d.sizeBytes) : 0,
    ),
  );

/** The disk that is fullest. */
export const fullestDisk = (l: ServerLoad) =>
  l.state?.disks
    .filter((d) => d.sizeBytes > 0n)
    .toSorted(
      (a, b) =>
        Number(b.usedBytes) / Number(b.sizeBytes) - Number(a.usedBytes) / Number(a.sizeBytes),
    )[0];

export const memoryOf = (l: ServerLoad) =>
  l.state && l.state.memoryTotal > 0n
    ? Number(l.state.memoryUsed) / Number(l.state.memoryTotal)
    : 0;

/** The projects of the last night, in a sentence. */
export function nightText(projects: number, problems: number): string {
  if (projects === 0) return "No project is backed up every night yet.";
  const all = projects === 1 ? "One project is" : `${capital(inWords(projects))} projects are`;
  return problems === 0
    ? `${all} backed up every night, and nothing is wrong.`
    : `${all} backed up every night. ${problems === 1 ? "With one, something is wrong." : `With ${inWords(problems).toLowerCase()}, something is wrong.`}`;
}
