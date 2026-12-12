// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { GetCurrentUserResponseSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { consoleNav } from "./nav.ts";

const links = (permissions: string[]) =>
  consoleNav(create(GetCurrentUserResponseSchema, { permissions }))
    .filter((item) => item.to)
    .map((item) => item.label);

describe("consoleNav", () => {
  it("shows sections by permission", () => {
    expect(links([])).toEqual(["Overview", "Your account"]);
    expect(links(["staff.read"])).toEqual(["Overview", "Staff and roles", "Your account"]);
    expect(links(["staff.read", "audit.read"])).toEqual([
      "Overview",
      "Staff and roles",
      "Audit log",
      "Your account",
    ]);
    expect(links(["audit.read", "jobs.read"])).toEqual([
      "Overview",
      "Audit log",
      "Jobs",
      "Your account",
    ]);
    expect(links(["nodes.read", "staff.read"])).toEqual([
      "Overview",
      "Servers",
      "Staff and roles",
      "Your account",
    ]);
    expect(links(["nodes.read", "hosting.read"])).toEqual([
      "Overview",
      "Servers",
      "Hosting accounts",
      "Your account",
    ]);
  });
});
