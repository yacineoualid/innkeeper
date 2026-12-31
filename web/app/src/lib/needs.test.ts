// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { NeedUrgency, OpenNeedSchema } from "@innkeeper/api";
import { Folder, House } from "lucide-react";
import { describe, expect, it } from "vitest";
import type { NavGroup } from "./nav.ts";
import {
  backWhen,
  greeting,
  groupOf,
  inHowLong,
  laterTimes,
  linkOf,
  others,
  sinceWhen,
  summary,
  waiting,
  when,
  withWaits,
} from "./needs.ts";

// A Wednesday.
const now = new Date(2026, 11, 30, 9, 11);
const at = (days: number, hour = 8, minute = 31) =>
  timestampFromDate(new Date(2026, 11, 30 + days, hour, minute));
const need = (more: MessageInitShape<typeof OpenNeedSchema> = {}) =>
  create(OpenNeedSchema, { id: "x", urgency: NeedUrgency.TODAY, count: 1, title: "It", ...more });

describe("the menu's numbers", () => {
  const groups: NavGroup[] = [
    { entries: [{ label: "Overview", icon: House, to: "/console" }] },
    {
      label: "Money",
      entries: [
        {
          label: "Bills",
          icon: Folder,
          to: "/console/sales/bills",
          tabs: [
            { label: "Bills", to: "/console/sales/bills" },
            { label: "Renewals", to: "/console/sales/renewals" },
          ],
        },
      ],
    },
    { label: "Servers", entries: [{ label: "Servers", icon: Folder, to: "/console/servers" }] },
  ];
  it("add up what is on the list, where it is settled", () => {
    const needs = [
      need({ link: "/console/sales/renewals", count: 4 }),
      need({ link: "/console/sales/bills" }),
      need({ link: "/console/servers/fra/disk?path=%2F" }),
      need({ link: "/console/servers/ber", awayUntil: at(1) }),
      need({ link: "/console/nowhere" }),
    ];
    const lit = withWaits(groups, needs).flatMap((g) => g.entries.map((e) => [e.label, e.waits]));
    expect(lit).toEqual([
      ["Overview", undefined],
      ["Bills", 5],
      ["Servers", 1],
    ]);
    expect(needs.map((n) => groupOf(groups, n))).toEqual([
      "Money",
      "Money",
      "Servers",
      "Servers",
      undefined,
    ]);
    expect(waiting(needs)).toHaveLength(4);
    expect(withWaits(groups, undefined)).toEqual(groups);
  });
  it("give the router what comes after the question mark", () => {
    expect(linkOf("/console/servers/x/disk?path=%2Fsrv")).toEqual({
      to: "/console/servers/x/disk",
      search: { path: "/srv" },
    });
    expect(linkOf("/panel/bills")).toEqual({ to: "/panel/bills" });
  });
});

describe("the words", () => {
  const some = (now: number, today: number) => [
    ...Array.from({ length: now }, () => need({ urgency: NeedUrgency.NOW })),
    ...Array.from({ length: today }, () => need()),
  ];
  it("say how much waits", () => {
    expect(summary([])).toBe("Nothing waits for you.");
    expect(summary(some(0, 1))).toBe("One thing waits. None of it is urgent.");
    expect(summary(some(1, 0))).toBe("One thing waits, and it is urgent.");
    expect(summary(some(2, 6))).toBe("Eight things wait, two of them now.");
    expect(summary(some(3, 0))).toBe("Three things wait, and all of it is urgent.");
    expect(summary(some(0, 14))).toBe("14 things wait. None of it is urgent.");
    expect(others(some(0, 5))).toBe("Five more, of which none is urgent");
    expect(others(some(1, 4))).toBe("Five more, of which one is urgent");
    expect(others(some(2, 3))).toBe("Five more, of which two are urgent");
    expect(others(some(2, 0))).toBe("Two more");
  });
  it("say since when, and in how long", () => {
    expect(sinceWhen(at(0), now)).toMatch(/^Since 0?8:31/);
    expect(sinceWhen(at(-1, 23), now)).toBe("Since yesterday");
    expect(sinceWhen(at(-3), now)).toBe("Since Sunday");
    expect(sinceWhen(at(-10), now)).toMatch(/^Since .*20/);
    expect(sinceWhen(undefined, now)).toBeUndefined();
    expect(inHowLong(at(0, 23), now)).toBe("Today");
    expect(inHowLong(at(1, 0), now)).toBe("Tomorrow");
    expect(inHowLong(at(9), now)).toBe("In 9 days");
    expect(when(need({ urgency: NeedUrgency.SOON, until: at(9), since: at(-1) }), now)).toBe(
      "In 9 days",
    );
    expect(when(need({ until: at(1), since: at(-1) }), now)).toBe("Until tomorrow");
    expect(when(need({ urgency: NeedUrgency.NOW, until: at(1), since: at(0) }), now)).toMatch(
      /^Since 0?8:31/,
    );
  });
  it("greet by the hour and the first name", () => {
    expect(greeting("Jonas Lind", now)).toBe("Good morning, Jonas");
    expect(greeting(" ", new Date(2026, 11, 30, 14))).toBe("Good afternoon");
    expect(greeting("Anna", new Date(2026, 11, 30, 23))).toBe("Good evening, Anna");
  });
});

describe("reminding later", () => {
  const names = (day: number) =>
    laterTimes(need(), new Date(2026, 11, day, 9, 11)).map((t) => t.name);
  it("offers mornings, and each of them once", () => {
    const [tomorrow, monday, week] = laterTimes(need(), now);
    expect([tomorrow?.at, monday?.at, week?.at]).toEqual([
      new Date(2026, 11, 31, 8),
      new Date(2027, 0, 4, 8),
      new Date(2027, 0, 6, 8),
    ]);
    expect(tomorrow?.detail).toMatch(/^Thursday, 0?8:00/);
    // On a Sunday, tomorrow is Monday, and on a Monday the next one is in a week.
    expect(names(27)).toEqual(["Tomorrow morning", "In a week"]);
    expect(names(28)).toEqual(["Tomorrow morning", "In a week"]);
    expect(names(29)).toEqual(["Tomorrow morning", "On Monday", "In a week"]);
  });
  it("brings back within an hour what is urgent", () => {
    const [only, ...rest] = laterTimes(need({ urgency: NeedUrgency.NOW }), now);
    expect(only?.at).toEqual(new Date(2026, 11, 30, 10, 11));
    expect(rest).toEqual([]);
  });
  it("says when something is back", () => {
    expect(backWhen(at(0, 10, 11), now)).toMatch(/^Back at 10:11/);
    expect(backWhen(at(1, 8, 0), now)).toMatch(/^Back tomorrow at 0?8:00/);
    expect(backWhen(at(5, 8, 0), now)).toBe("Back on Monday");
  });
});
