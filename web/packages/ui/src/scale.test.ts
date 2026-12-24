// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { niceMax, tickLabel, timeTicks } from "./scale.ts";

describe("niceMax", () => {
  it.each([
    [0, 1],
    [Number.NaN, 1],
    [0.03, 0.05],
    [1, 1],
    [1.01, 2],
    [7, 10],
    [340, 500],
  ])("%f ends at %f", (value, want) => {
    expect(niceMax(value)).toBeCloseTo(want, 9);
  });

  it("is round in the unit that bytes are shown in", () => {
    const mib = 1024 * 1024;
    expect(niceMax(3 * mib, 1024)).toBe(5 * mib);
    expect(niceMax(300 * mib, 1024)).toBe(500 * mib);
    expect(niceMax(700 * mib, 1024)).toBe(1024 * mib);
    expect(niceMax(100, 1024)).toBe(100);
    expect(niceMax(0, 1024)).toBe(1024);
  });
});

describe("timeTicks", () => {
  const at = (day: number, hour: number, minute = 0) =>
    new Date(2026, 11, day, hour, minute).getTime();

  it("are at round times", () => {
    expect(timeTicks(at(24, 10, 7), at(24, 11, 7), 6)).toEqual(
      [10, 20, 30, 40, 50, 60].map((m) => at(24, 10, m)),
    );
    expect(timeTicks(at(23, 11), at(24, 11), 4)).toEqual([
      at(23, 12),
      at(23, 18),
      at(24, 0),
      at(24, 6),
    ]);
  });

  it("are midnights for longer times, and never too many", () => {
    const week = timeTicks(at(17, 11), at(24, 11), 7);
    expect(week).toEqual([18, 19, 20, 21, 22, 23, 24].map((d) => at(d, 0)));
    const long = timeTicks(at(1, 11) - 90 * 24 * 3600_000, at(1, 11), 5);
    expect(long.length).toBeGreaterThan(1);
    expect(long.length).toBeLessThanOrEqual(5);
  });

  it("have the date at midnight", () => {
    expect(tickLabel(at(24, 0))).toContain("24");
    expect(tickLabel(at(24, 9, 5))).toContain("05");
  });
});
