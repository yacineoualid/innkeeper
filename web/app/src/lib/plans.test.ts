// SPDX-License-Identifier: AGPL-3.0-only

import { LimitKind } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  describeLimit,
  describePlan,
  limitInfo,
  limitKinds,
  planDraft,
  planLimits,
  starterPlans,
} from "./plans.ts";

describe("plans", () => {
  it("knows every kind of limit of the contract", () => {
    const kinds = Object.values(LimitKind).filter((k) => typeof k === "number" && k !== 0);
    expect(limitKinds.map((k) => k.kind).toSorted((a, b) => a - b)).toEqual(kinds);
  });

  it("says limits for people", () => {
    expect(describeLimit({ kind: LimitKind.CPU, most: 150n })).toBe("1.5 CPUs");
    expect(describeLimit({ kind: LimitKind.DISK_SPACE, most: 10n << 30n })).toBe("10 GiB");
    expect(describeLimit({ kind: LimitKind.SITES, most: undefined })).toBe("No limit");
    expect(describeLimit({ kind: LimitKind.SITES, most: 0n })).toBe("None");
    expect(describeLimit({ kind: LimitKind.SSH, most: undefined })).toBe("Allowed");
    expect(describeLimit({ kind: LimitKind.SSH, most: 0n })).toBe("Not allowed");
    expect(describeLimit({ kind: LimitKind.DISK_SPEED, most: 50_000_000n })).toBe("50 MB/s");
    expect(describeLimit({ kind: LimitKind.NETWORK_SPEED, most: 1_500_000n })).toBe("1.5 Mbit/s");
    expect(describeLimit({ kind: 99 as LimitKind, most: 7n })).toBe("7");
    expect(describePlan({ limits: starterPlans[0]?.limits ?? [] })).toBe(
      "1 CPU · 1 GiB memory · 10 GiB disk space · 1 site · 2 databases · no container apps · 10 mailboxes",
    );
    expect(describePlan({ limits: [] })).toBe(
      "no limit on disk space · any number of sites · any number of databases · any number of container apps · any number of mailboxes",
    );
  });

  it("turns a form into limits and back", () => {
    for (const { limits } of starterPlans) {
      const again = planLimits(planDraft(limits));
      expect("limits" in again && again.limits).toEqual(limits);
    }
    // As a project has it that may use all of a server.
    const all = planDraft([{ kind: LimitKind.MEMORY, most: 16_379_568_128n }]);
    expect(all).toEqual({ [LimitKind.MEMORY]: "15620" });
    expect("limits" in planLimits(all)).toBe(true);
    const some = planLimits({ [LimitKind.DISK_SPACE]: "0.5", [LimitKind.SSH]: "no" });
    expect("limits" in some && some.limits.map((l) => [l.kind, l.most])).toEqual([
      [LimitKind.DISK_SPACE, 512n << 20n],
      [LimitKind.SSH, 0n],
    ]);
  });

  it("says what is wrong with a field", () => {
    const wrong = (kind: LimitKind, text: string) => {
      const r = planLimits({ [kind]: text });
      return "error" in r ? r.error : undefined;
    };
    expect(wrong(LimitKind.CPU, "")).toBe("CPU must be a whole number from 10 to 6,400.");
    expect(wrong(LimitKind.SITES, "")).toBeUndefined();
    expect(wrong(LimitKind.SITES, "1.5")).toBe(
      "Sites must be a whole number from 0 to 100,000, or empty for no limit.",
    );
    expect(wrong(LimitKind.SITES, "many")).toContain("Sites must be");
    expect(wrong(LimitKind.DISK_SPACE, "0.1")).toContain("a number from 0.25");
    expect(limitInfo(99 as LimitKind)).toBeUndefined();
  });
});
