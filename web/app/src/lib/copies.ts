// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import { type Backup, BackupKind } from "@innkeeper/api";
import type { DayChoice } from "@innkeeper/ui";
import { backupKinds, usable } from "./backups.ts";
import { clockTime, dayHeading } from "./glance.ts";

// Backups by the day on which they were taken (ADR-0082).

type Taken = { startedAt?: Timestamp; createdAt?: Timestamp };

/** When a backup was taken. */
export function takenAt(b: Taken): Date {
  const at = b.startedAt ?? b.createdAt;
  return at ? timestampDate(at) : new Date(0);
}

const longDay = (d: Date) =>
  d.toLocaleDateString(undefined, { weekday: "long", day: "numeric", month: "long" });

/** The day of a backup as a heading, such as "Tuesday, 29 December". */
export const backupDay = (b: Taken) => longDay(takenAt(b));

/** The days of which there are backups, the last one first. Of several on one day, each has its time. */
export function backupDays(backups: Backup[], now = new Date()): DayChoice[] {
  const all = backups.filter(usable).map((b) => ({ b, at: takenAt(b) }));
  const day = (d: Date) => d.toDateString();
  return all.map(({ b, at }) => {
    const near = dayHeading(at, now);
    const several = all.filter((o) => day(o.at) === day(at)).length > 1;
    return {
      id: b.id,
      top:
        near === "Today" || near === "Yesterday"
          ? near
          : at.toLocaleDateString(undefined, { weekday: "short" }),
      day: at.getDate(),
      bottom: several ? clockTime(at) : at.toLocaleDateString(undefined, { month: "short" }),
      label: [
        longDay(at),
        clockTime(at),
        b.kind === BackupKind.NIGHTLY ? "" : backupKinds[b.kind].toLowerCase(),
      ]
        .filter(Boolean)
        .join(", "),
    };
  });
}

/** For how long backups are kept, such as "7 nights, 4 weeks and 6 months": what there is of each. */
export const keptFor = (keep: { days: number; weeks: number; months: number }) =>
  (
    [
      [keep.days, "night", "nights"],
      [keep.weeks, "week", "weeks"],
      [keep.months, "month", "months"],
    ] as const
  )
    .filter(([n]) => n > 0)
    .map(([n, one, more]) => ({ n, what: n === 1 ? one : more }));
