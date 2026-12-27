// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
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
      "Advice",
      "Guard",
      "Updates",
      "Staff and roles",
      "Your account",
    ]);
    expect(links(["nodes.read", "hosting.read"])).toEqual([
      "Overview",
      "Servers",
      "Advice",
      "Guard",
      "Updates",
      "Projects",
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

  it("shows customers where the profile has them", () => {
    const shared = create(GetInstallationResponseSchema, {
      setupFinished: true,
      features: ["customers"],
    });
    expect(links(["customers.read"], shared)).toEqual(["Overview", "Customers", "Your account"]);
    expect(links(["customers.read"])).toEqual(["Overview", "Your account"]);
    expect(links(["plans.read"], shared)).toEqual(["Overview", "Plans", "Your account"]);
    expect(links(["plans.read"])).toEqual(["Overview", "Your account"]);
    expect(links(["projects.manage"], shared)).toContain("Reports");
    expect(links(["projects.manage"])).not.toContain("Reports");
    expect(links([], shared)).toEqual(["Overview", "Your account"]);
  });

  it("hides planned sections that the profile turns off", () => {
    expect(planned([])).toEqual([]);
    expect(planned(["support", "customers", "multi_server"])).toEqual(["Support"]);
    expect(planned(["commerce", "support"])).toEqual(["Support"]);
  });

  it("shows sales where something is sold, to those whose role has them", () => {
    const selling = create(GetInstallationResponseSchema, {
      setupFinished: true,
      features: ["commerce", "customers"],
    });
    expect(links(["sales.read"], selling)).toEqual(["Overview", "Sales", "Your account"]);
    expect(links([], selling)).toEqual(["Overview", "Your account"]);
    expect(links(["sales.read"])).toEqual(["Overview", "Your account"]);
  });
});

describe("panelNav", () => {
  const items = (
    features: string[],
    me: MessageInitShape<typeof GetCurrentUserResponseSchema> = { role: "owner" },
    domains = false,
  ) =>
    panelNav(
      create(GetCurrentUserResponseSchema, me),
      create(GetInstallationResponseSchema, { setupFinished: true, features }),
      domains,
    ).map((item) => (item.to ? item.label : `${item.label} (${item.milestone})`));

  it("shows projects, the planned sections, and the way to the console", () => {
    expect(items([])).toEqual(["Projects", "Email (P2)", "Admin console"]);
  });

  it("shows customers their projects, people and account, and nothing of what is to come", () => {
    const customer = (...permissions: string[]) => ({ customers: [{ permissions }] });
    const all = ["commerce", "support", "customers"];
    expect(items(all, customer("hosting.read", "people.read"))).toEqual([
      "Projects",
      "People",
      "Your account",
    ]);
    expect(items(all, customer("hosting.read"))).toEqual(["Projects", "Your account"]);
    expect(items(all, { guest: true })).toEqual(["Projects", "Your account"]);
    // Their domains, as soon as they have one, and only for those who see what is paid for.
    const paying = customer("billing.read");
    expect(items(all, paying)).toEqual(["Projects", "What you have", "Bills", "Your account"]);
    expect(items(all, paying, true)).toEqual([
      "Projects",
      "What you have",
      "Domains",
      "Bills",
      "Your account",
    ]);
    expect(items(all, customer("hosting.read"), true)).toEqual(["Projects", "Your account"]);
    // Somebody of the staff who looks as a customer.
    expect(items(all, { ...customer("hosting.read"), look: { id: "l1" } })).toEqual(["Projects"]);
  });

  it("adds billing and support where the profile has them", () => {
    expect(items(["commerce", "support"])).toEqual([
      "Projects",
      "Email (P2)",
      "Billing (P3)",
      "Support (P3)",
      "Admin console",
    ]);
  });
});
