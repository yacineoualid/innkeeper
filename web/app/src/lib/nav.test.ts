// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { GetCurrentUserResponseSchema, GetInstallationResponseSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { consoleNav, panelNav, resellerNav } from "./nav.ts";
import { homeOf } from "./session.ts";

const finished = create(GetInstallationResponseSchema, { setupFinished: true });

const links = (permissions: string[], installation = finished) =>
  consoleNav(create(GetCurrentUserResponseSchema, { permissions }), installation)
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
      "Domains",
      "Your account",
    ]);
    expect(links(["settings.read"])).toEqual(["Overview", "Your account", "Settings"]);
    expect(links(["nodes.manage"])).toEqual(["Overview", "Moves", "Your account"]);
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

  it("shows the support desk to those who answer, with how many wait", () => {
    const helping = create(GetInstallationResponseSchema, {
      setupFinished: true,
      features: ["support", "customers"],
    });
    expect(links(["support.read"], helping)).toEqual(["Overview", "Support", "Your account"]);
    expect(links([], helping)).toEqual(["Overview", "Your account"]);
    expect(links(["support.read"])).toEqual(["Overview", "Your account"]);
    const me = create(GetCurrentUserResponseSchema, { permissions: ["support.read"] });
    expect(consoleNav(me, helping, false, 3).find((i) => i.label === "Support")?.waits).toBe(3);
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
    help?: { offered: boolean; tickets: number; answered: number },
  ) =>
    panelNav(
      create(GetCurrentUserResponseSchema, me),
      create(GetInstallationResponseSchema, { setupFinished: true, features }),
      domains,
      help,
    ).map((item) => (item.waits ? `${item.label} ${item.waits}` : item.label));

  it("shows the staff projects, and the way to the console", () => {
    expect(items(["commerce", "support"])).toEqual(["Projects", "Admin console"]);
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

  it("shows help where somebody answers, or has answered", () => {
    const guest = { guest: true };
    const help = (offered: boolean, tickets: number, answered: number) =>
      items([], guest, false, { offered, tickets, answered });
    expect(help(true, 0, 0)).toEqual(["Projects", "Help", "Your account"]);
    expect(help(true, 4, 2)).toEqual(["Projects", "Help 2", "Your account"]);
    expect(help(false, 1, 0)).toEqual(["Projects", "Help", "Your account"]);
    expect(help(false, 0, 0)).toEqual(["Projects", "Your account"]);
    const looks = { ...guest, look: { id: "l1" } };
    expect(items([], looks, false, { offered: true, tickets: 1, answered: 1 })).toEqual([
      "Projects",
    ]);
  });
});

describe("a reseller's sections", () => {
  const rosa = create(GetCurrentUserResponseSchema, {
    customers: [{ customerId: "agency", name: "Rosas Agency", reseller: true }],
  });
  const names = (items: { label: string }[]) => items.map((i) => i.label);
  const side = (...may: string[]) => ({
    resellerId: "agency",
    name: "Rosas Agency",
    staff: false,
    stopped: false,
    firmId: "",
    former: false,
    can: (p: string) => may.includes(p),
  });

  it("are what is theirs, and nothing of the host's", () => {
    expect(names(resellerNav(side("customers.read", "projects.read", "plans.read")))).toEqual([
      "Overview",
      "Customers",
      "Projects",
      "Domains",
      "Plans",
      "What is your own",
      "Your account",
    ]);
    expect(names(resellerNav(side()))).toEqual(["Overview", "What is your own", "Your account"]);
    expect(names(resellerNav(side("brands.manage")))).toContain("Name and look");
    expect(names(resellerNav(side("programs.manage")))).toContain("Programs");
    expect(names(resellerNav(side("support.read")))).not.toContain("Support");
    expect(resellerNav(side("support.read"), true, 2)).toContainEqual(
      expect.objectContaining({ label: "Support", waits: 2 }),
    );
  });

  it("have sales for one who sells here, or could", () => {
    expect(names(resellerNav(side("sales.read"), true, 0, true))).toContain("Sales");
    expect(names(resellerNav(side("customers.read"), true))).not.toContain("Sales");
  });

  it("are the books alone for one who sold here and is no reseller any more", () => {
    const was = (role: string, resellerPermissions: string[]) =>
      create(GetCurrentUserResponseSchema, {
        customers: [
          { customerId: "agency", name: "Rosas Agency", role, firmId: "f1", resellerPermissions },
        ],
      });
    const owner = was("owner", ["sales.read"]);
    expect(names(panelNav(owner, finished))).toContain("What you sold");
    expect(homeOf(owner)).toBe("/console");
    const member = was("member", []);
    expect(names(panelNav(member, finished))).not.toContain("What you sold");
    expect(homeOf(member)).toBe("/panel");
  });

  it("are one click from the panel, but not for whoever looks as a customer", () => {
    expect(names(panelNav(rosa, finished))).toContain("Your customers");
    const looks = create(GetCurrentUserResponseSchema, {
      customers: rosa.customers,
      look: { customerName: "x" },
    });
    expect(names(panelNav(looks, finished))).not.toContain("Your customers");
  });

  it("are where they start", () => {
    expect(homeOf(rosa)).toBe("/console");
    expect(
      homeOf(create(GetCurrentUserResponseSchema, { customers: rosa.customers, look: {} })),
    ).toBe("/panel");
    const anna = create(GetCurrentUserResponseSchema, { customers: [{ customerId: "bakery" }] });
    expect(homeOf(anna)).toBe("/panel");
  });
});
