// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { bestLanguage, otherLanguages } from "./languages.ts";

describe("bestLanguage", () => {
  it.each([
    [["en", "de"], ["de-CH", "en"], "de"],
    [["en", "de"], ["fr", "EN-gb", "de"], "en"],
    [["de", "en"], ["fr"], "de"],
    [["en"], ["de"], "en"],
    [[], ["de"], "en"],
  ])("of %j, whoever reads %j gets %s", (there, reads, want) => {
    expect(bestLanguage(there, reads)).toBe(want);
  });
});

it("knows the others", () => {
  expect(otherLanguages("de").map((l) => l.code)).toEqual(["en"]);
  expect(otherLanguages("en").map((l) => l.code)).toEqual(["de"]);
});
