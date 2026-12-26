// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { errorMessage } from "./errors.ts";

describe("errorMessage", () => {
  it("shows what Innkeeper says, also of others who do not answer it", () => {
    expect(errorMessage(new ConnectError("the name is taken", Code.AlreadyExists))).toBe(
      "The name is taken.",
    );
    expect(
      errorMessage(new ConnectError("the provider does not accept the key", Code.Unavailable)),
    ).toBe("The provider does not accept the key.");
  });

  it("says that Innkeeper did not answer only if it said nothing", () => {
    for (const e of [
      new ConnectError("HTTP 502", Code.Unavailable),
      new ConnectError("", Code.Unavailable),
      new ConnectError("Failed to fetch", Code.Unknown),
    ]) {
      expect(errorMessage(e)).toMatch(/^Innkeeper did not answer/);
    }
  });

  it("has something to say of anything", () => {
    expect(errorMessage(new Error("Too large."))).toBe("Too large.");
    expect(errorMessage("odd")).toBe("Something went wrong.");
  });
});
