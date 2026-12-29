// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { forEach } from "./each.ts";
import { StepUpCancelled } from "./stepup.ts";

const later = () => new Promise((resolve) => setTimeout(resolve, 1));

describe("doing the same for many", () => {
  it("does a few at a time, the first alone, and goes on after a failure", async () => {
    let now = 0;
    const most: number[] = [];
    const seen: number[] = [];
    const out = await forEach(
      [1, 2, 3, 4, 5, 6],
      async (n) => {
        most.push(++now);
        await later();
        now--;
        if (n === 3) throw new Error("not this one");
        return n * 10;
      },
      (done) => seen.push(done),
      2,
    );
    expect(out.map((o) => o.value ?? o.problem)).toEqual([10, 20, "not this one", 40, 50, 60]);
    expect(out.map((o) => o.item)).toEqual([1, 2, 3, 4, 5, 6]);
    expect(most.slice(0, 2)).toEqual([1, 1]);
    expect(Math.max(...most)).toBe(2);
    expect(seen).toEqual([1, 2, 3, 4, 5, 6]);
  });

  it("does nothing for nobody", async () => {
    expect(await forEach([], later)).toEqual([]);
  });

  it("stops if somebody does not confirm who they are", async () => {
    const tried: number[] = [];
    await expect(
      forEach([1, 2, 3], async (n) => {
        tried.push(n);
        throw new StepUpCancelled();
      }),
    ).rejects.toThrow(StepUpCancelled);
    expect(tried).toEqual([1]);
  });
});
