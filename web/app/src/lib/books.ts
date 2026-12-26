// SPDX-License-Identifier: AGPL-3.0-only

import { dayText } from "./billing.ts";

/** A time that the tax office wants figures for. */
export interface Span {
  id: string;
  label: string;
  first: Date;
  last: Date;
}

const day = (y: number, m: number, d: number) => new Date(Date.UTC(y, m, d));

function span(label: string, first: Date, last: Date): Span {
  return { id: `${dayText(first)} ${dayText(last)}`, label, first, last };
}

/** The last quarters, the one that goes on first. */
export function quarters(today: Date, count = 9): Span[] {
  const year = today.getUTCFullYear();
  const quarter = Math.floor(today.getUTCMonth() / 3);
  return Array.from({ length: count }, (_, i) => {
    const first = day(year, (quarter - i) * 3, 1);
    const last = day(first.getUTCFullYear(), first.getUTCMonth() + 3, 0);
    const label = `Quarter ${Math.floor(first.getUTCMonth() / 3) + 1} of ${first.getUTCFullYear()}`;
    return span(label, first, last);
  });
}

const monthName = new Intl.DateTimeFormat(undefined, {
  month: "long",
  year: "numeric",
  timeZone: "UTC",
});

/** The last months, the one that goes on first. */
export function months(today: Date, count = 13): Span[] {
  return Array.from({ length: count }, (_, i) => {
    const first = day(today.getUTCFullYear(), today.getUTCMonth() - i, 1);
    return span(
      monthName.format(first),
      first,
      day(first.getUTCFullYear(), first.getUTCMonth() + 1, 0),
    );
  });
}

/** The last years, the one that goes on first. */
export function years(today: Date, count = 3): Span[] {
  return Array.from({ length: count }, (_, i) => {
    const y = today.getUTCFullYear() - i;
    return span(String(y), day(y, 0, 1), day(y, 11, 31));
  });
}
