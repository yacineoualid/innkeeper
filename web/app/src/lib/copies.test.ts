// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { BackupKind, BackupSchema, BackupState } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { backupDays, keptFor } from "./copies.ts";

const taken = (id: string, at: Date, kind = BackupKind.NIGHTLY, state = BackupState.SUCCEEDED) =>
  create(BackupSchema, { id, kind, state, startedAt: timestampFromDate(at) });
const on = (day: number, hour = 2) => new Date(2026, 11, day, hour, 14);

describe("the days of backups", () => {
  it("are named by how near they are, and several of one day by their time", () => {
    const days = backupDays(
      [
        taken("b6", on(31, 14), BackupKind.MANUAL),
        taken("b5", on(31)),
        taken("b4", on(30), BackupKind.NIGHTLY, BackupState.FAILED),
        taken("b3", on(30), BackupKind.NIGHTLY, BackupState.INCOMPLETE),
        taken("b1", on(20)),
      ],
      on(31, 18),
    );
    expect(days.map((d) => [d.id, d.top, d.day, d.bottom])).toEqual([
      ["b6", "Today", 31, "02:14 PM"],
      ["b5", "Today", 31, "02:14 AM"],
      ["b3", "Yesterday", 30, "Dec"],
      ["b1", "Sun", 20, "Dec"],
    ]);
    expect(days[0]?.label).toBe("Thursday, December 31, 02:14 PM, by hand");
    expect(days[3]?.label).toBe("Sunday, December 20, 02:14 AM");
  });

  it("are kept for so long, without what there is none of", () => {
    expect(keptFor({ days: 7, weeks: 1, months: 0 })).toEqual([
      { n: 7, what: "nights" },
      { n: 1, what: "week" },
    ]);
  });
});
