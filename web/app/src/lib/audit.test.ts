// SPDX-License-Identifier: AGPL-3.0-only

import { readFileSync } from "node:fs";
import { expect, it } from "vitest";
import { describeAction } from "./audit.ts";

it("has words for all that the control plane writes down", () => {
  const go = readFileSync("../../internal/audit/audit.go", "utf8");
  const actions = [...go.matchAll(/^\tAction\w+\s+=\s+"([^"]+)"/gm)].map((m) => m[1] ?? "");
  expect(actions.length).toBeGreaterThan(200);
  expect(actions.filter((a) => describeAction(a) === a)).toEqual([]);
});
