// SPDX-License-Identifier: AGPL-3.0-only

import { isNotFound } from "@tanstack/react-router";
import { describe, expect, it } from "vitest";
import { onlyInDevelopment } from "./prototypes.ts";

describe("onlyInDevelopment", () => {
  it("shows a prototype in development only", () => {
    expect(() => onlyInDevelopment(true)).not.toThrow();
    let thrown: unknown;
    try {
      onlyInDevelopment(false);
    } catch (e) {
      thrown = e;
    }
    expect(isNotFound(thrown)).toBe(true);
  });
});
