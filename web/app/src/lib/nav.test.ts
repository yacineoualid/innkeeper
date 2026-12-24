// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { GetCurrentUserResponseSchema, GetInstallationResponseSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { consoleNav, panelNav } from "./nav.ts";

const finished = create(GetInstallationResponseSchema, { setupFinished: true });

const links = (permissions: string[], installation = finished) =>
  consoleNav(create(GetCurrentUserResponseSchema, { permissions }), installation)
    .filter((item) => item.to)
    .map((item) => item.label);

const planned = (features: string[]) =>
  consoleNav(
    create(GetCurrentUserResponseSchema),
    create(GetInstallationResponseSchema, { setupFinished: true, features }),
  )
    .filter((item) => !item.to)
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
      "Guard",
      "Staff and roles",
      "Your account",
    ]);
    expect(links(["nodes.read", "hosting.read"])).toEqual([
      "Overview",
      "Servers",
      "Guard",
      "Hosting accounts",
      "Your account",
    ]);
    expect(links(["settings.read"])).toEqual(["Overview", "Your account", "Settings"]);
  });

  it("offers to finish setup to those who can", () => {
    const settingUp = create(GetInstallationResponseSchema, { setupFinished: false });
    expect(links(["settings.read", "settings.manage"], settingUp)).toEqual([
      "Overview",
      "Finish setup",
      "Your account",
      "Settings",
    ]);
    expect(links(["settings.read"], settingUp)).toEqual(["Overview", "Your account", "Settings"]);
  });

  it("hides planned sections that the profile turns off", () => {
    expect(planned([])).toEqual(["Sites and apps"]);
    expect(planned(["support", "customers", "multi_server"])).toEqual([
      "Sites and apps",
      "Support",
    ]);
    expect(planned(["commerce", "support"])).toEqual([
      "Sites and apps",
      "Customers and billing",
      "Support",
    ]);
  });
});

describe("panelNav", () => {
  const items = (features: string[], signedIn = true) =>
    panelNav(
      signedIn ? create(GetCurrentUserResponseSchema) : undefined,
      create(GetInstallationResponseSchema, { setupFinished: true, features }),
    ).map((item) => (item.to ? item.label : `${item.label} (${item.milestone})`));

  it("shows projects, the planned sections, and the way to the console", () => {
    expect(items([])).toEqual(["Projects", "Email (P2)", "Domains and DNS (P3)", "Admin console"]);
  });

  it("adds billing and support where the profile has them", () => {
    expect(items(["commerce", "support"])).toEqual([
      "Projects",
      "Email (P2)",
      "Domains and DNS (P3)",
      "Billing (P3)",
      "Support (P3)",
      "Admin console",
    ]);
  });
});
