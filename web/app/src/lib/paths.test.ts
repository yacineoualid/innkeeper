// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { isLocalPath } from "./paths.ts";

describe("isLocalPath", () => {
  it.each([
    ["/console", true],
    ["/console?tab=servers#top", true],
    ["/", true],
    ["//evil.example/console", false],
    ["/\\evil.example", false],
    ["https://evil.example", false],
    ["javascript:alert(1)", false],
    ["console", false],
    ["", false],
  ])("%s → %s", (path, want) => {
    expect(isLocalPath(path)).toBe(want);
  });
});
