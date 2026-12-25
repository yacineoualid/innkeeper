// SPDX-License-Identifier: Apache-2.0

/**
 * The end of an axis from 0 that has room for value: 1, 2 or 5 times a power of
 * ten. With base 1024, for bytes, it is so in the unit that is shown, such as
 * 50 MiB.
 */
export function niceMax(value: number, base: 1000 | 1024 = 1000): number {
  if (!(value > 0) || !Number.isFinite(value)) return base === 1024 ? base : 1;
  let unit = 1;
  if (base === 1024) while (value / unit >= 1024) unit *= 1024;
  const n = value / unit;
  const power = 10 ** Math.floor(Math.log10(n));
  for (const step of [1, 2, 5, 10]) {
    if (n <= step * power * (1 + 1e-9)) {
      const nice = step * power;
      // 1,000 MiB is 1 GiB for whoever reads it.
      return base === 1024 && nice >= 1000 ? unit * 1024 : nice * unit;
    }
  }
  return value;
}

const minute = 60_000;
const hour = 60 * minute;
const day = 24 * hour;
const intervals = [
  ...[5, 10, 15, 30].map((n) => n * minute),
  ...[1, 2, 3, 6, 12].map((n) => n * hour),
  ...[1, 2, 7, 14, 30].map((n) => n * day),
];

/**
 * At most count moments between from and until for the labels of a time axis,
 * at round times of the reader's clock.
 */
export function timeTicks(from: number, until: number, count: number): number[] {
  const length = until - from;
  const last = intervals[intervals.length - 1] as number;
  const interval = intervals.find((i) => length / i <= count) ?? last;
  const at = new Date(from);
  at.setHours(0, 0, 0, 0);
  const ticks: number[] = [];
  // A day may have 23 or 25 hours, so days are counted by the calendar.
  while (at.getTime() < until && ticks.length <= count) {
    if (at.getTime() >= from) ticks.push(at.getTime());
    if (interval >= day) at.setDate(at.getDate() + interval / day);
    else at.setTime(at.getTime() + interval);
  }
  return ticks;
}

const clock = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" });
const calendar = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short" });

/** A tick's label: the date at midnight, and the time otherwise. */
export function tickLabel(at: number): string {
  const d = new Date(at);
  return d.getHours() === 0 && d.getMinutes() === 0 ? calendar.format(d) : clock.format(d);
}

/** A moment in full, for one point of a chart. */
export function momentLabel(at: number): string {
  return `${calendar.format(at)}, ${clock.format(at)}`;
}
