// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { afterSignIn, isLocalPath } from "./paths.ts";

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

describe("afterSignIn", () => {
  it.each([
    ["/console/accounts", "/console/accounts"],
    ["/console?tab=servers", "/console?tab=servers"],
    ["/sign-in", undefined],
    ["/sign-in?redirect=%2Fconsole", undefined],
    ["/sign-in/", undefined],
    ["/sign-inside", "/sign-inside"],
    ["//evil.example/console", undefined],
    [42, undefined],
    [undefined, undefined],
  ])("%s → %s", (path, want) => {
    expect(afterSignIn(path)).toBe(want);
  });
});
