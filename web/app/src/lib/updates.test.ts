// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { UpdateResult, UpdateRunSchema, UpdateStep } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { linesOf, names, standing } from "./updates.ts";

function lines(step: UpdateStep, result = UpdateResult.UNSPECIFIED, backingUp = false) {
  const run = create(UpdateRunSchema, { backingUp, servers: [{ step, result }] });
  const [server] = run.servers;
  if (!server) throw new Error("no server");
  return linesOf(run, server, "0.1.0").map((l) => `${l.progress}: ${l.text.split(/[ ,.]/)[0]}`);
}

describe("linesOf", () => {
  it("follows an update", () => {
    expect(lines(UpdateStep.UNSPECIFIED, UpdateResult.UNSPECIFIED, true)).toEqual([
      "now: Back",
      "next: Look",
      "next: Load",
      "next: Install",
      "next: Look",
    ]);
    expect(lines(UpdateStep.INSTALL)).toEqual([
      "done: Look",
      "done: Load",
      "now: Install",
      "next: Look",
    ]);
    expect(lines(UpdateStep.CHECK, UpdateResult.INSTALLED)).toEqual([
      "done: Look",
      "done: Load",
      "done: Install",
      "done: Look",
    ]);
  });

  it("shows where it ended, and the way back", () => {
    expect(lines(UpdateStep.LOAD, UpdateResult.REFUSED)).toEqual([
      "done: Look",
      "failed: Load",
      "next: Install",
      "next: Look",
    ]);
    const back = ["done: Look", "done: Load", "failed: Install"];
    expect(lines(UpdateStep.BACK)).toEqual([...back, "now: Go"]);
    expect(lines(UpdateStep.BACK, UpdateResult.WENT_BACK)).toEqual([...back, "done: Go"]);
    expect(lines(UpdateStep.BACK, UpdateResult.BROKEN)).toEqual([...back, "failed: Go"]);
  });
});

describe("standing and names", () => {
  it("is in words", () => {
    expect(standing(UpdateResult.UNSPECIFIED).label).toBe("Under way");
    expect(standing(UpdateResult.WENT_BACK)).toEqual({ label: "Went back", tone: "warning" });
    expect(names([])).toBe("");
    expect(names(["a"])).toBe("a");
    expect(names(["a", "b"])).toBe("a and b");
    expect(names(["a", "b", "c"])).toBe("a, b and c");
  });
});
