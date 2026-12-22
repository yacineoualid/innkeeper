// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { diffLines } from "./diff.ts";

const show = (before: string, after: string, around?: number) =>
  diffLines(before, after, around).map(
    (l) => ({ same: " ", removed: "-", added: "+", gap: "" })[l.kind] + l.text,
  );

describe("diffLines", () => {
  it("shows a changed line with those around it", () => {
    expect(show("a\nb\nc\nd\ne\nf\n", "a\nb\nc\nD\ne\nf\n", 1)).toEqual([
      "…",
      " c",
      "-d",
      "+D",
      " e",
      "…",
    ]);
  });
  it("shows added and removed lines", () => {
    expect(show("a\nb", "x\na\nb")).toEqual(["+x", " a", " b"]);
    expect(show("a\nb\nc", "a\nc")).toEqual([" a", "-b", " c"]);
  });
  it("shows nothing but a gap for the same text", () => {
    expect(show("a\nb\n", "a\nb")).toEqual(["…"]);
  });
  it("compares with nothing", () => {
    expect(show("", "a\nb")).toEqual(["-", "+a", "+b"]);
  });
});
