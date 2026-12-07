// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError } from "@connectrpc/connect";
import { StepUpRequiredSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { isStepUpRequired } from "./stepup.ts";

describe("isStepUpRequired", () => {
  it("finds the StepUpRequired detail", () => {
    const err = new ConnectError("confirm", Code.PermissionDenied, undefined, [
      { desc: StepUpRequiredSchema, value: {} },
    ]);
    expect(isStepUpRequired(err)).toBe(true);
  });

  it("ignores other errors", () => {
    expect(isStepUpRequired(new ConnectError("no", Code.PermissionDenied))).toBe(false);
    expect(isStepUpRequired(new Error("boom"))).toBe(false);
    expect(isStepUpRequired(undefined)).toBe(false);
  });
});
