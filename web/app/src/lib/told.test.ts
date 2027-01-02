// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { titleOf } from "./told.ts";

describe("the title of a page", () => {
  it("says what is on it, where, and whose it is", () => {
    const whose = "Nordlicht Hosting";
    expect(titleOf("Email", { place: "tulips", whose })).toBe("Email – tulips – Nordlicht Hosting");
    expect(titleOf("fra-1", { part: "What it does", whose })).toBe(
      "fra-1: What it does – Nordlicht Hosting",
    );
  });

  it("says nothing twice", () => {
    expect(titleOf("tulips", { part: "tulips", place: "tulips", whose: "Innkeeper" })).toBe(
      "tulips – Innkeeper",
    );
  });
});
