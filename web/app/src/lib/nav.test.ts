// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { GetCurrentUserResponseSchema, GetInstallationResponseSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { barEntries, consoleNav, type NavGroup, openEntry, panelNav, resellerNav } from "./nav.ts";
import { salesSections } from "./sales.ts";
import { homeOf, Permission } from "./session.ts";

const finished = create(GetInstallationResponseSchema, { setupFinished: true });

const entries = (groups: NavGroup[]) => groups.flatMap((g) => g.entries);
/** All pages to which a menu leads, by their names. */
const pages = (groups: NavGroup[]) =>
  entries(groups).flatMap((e) => (e.tabs ?? [e]).map((p) => p.label));
const names = (groups: NavGroup[]) => entries(groups).map((e) => e.label);

const links = (permissions: string[], installation = finished) =>
  pages(consoleNav(create(GetCurrentUserResponseSchema, { permissions }), installation));

const everything = create(GetInstallationResponseSchema, {
  setupFinished: true,
  features: ["customers", "resellers", "commerce", "support"],
});
const owner = create(GetCurrentUserResponseSchema, {
  role: "owner",
  permissions: Object.values(Permission),
});

describe("consoleNav", () => {
  it("has groups, with what belongs together in one entry", () => {
    const menu = consoleNav(owner, everything, { ai: true });
    expect(menu.map((g) => [g.label, g.entries.map((e) => e.label)])).toEqual([
      [undefined, ["Overview", "Ask"]],
      ["Customers", ["Customers", "Projects", "Domains", "Moves"]],
      ["Money", ["Orders and shop", "Bills", "Products and plans", "Numbers", "Seller and taxes"]],
      ["Support", ["Tickets", "Help pages and news"]],
      ["Servers", ["Servers", "Security", "Updates"]],
      [undefined, ["Settings"]],
    ]);
  });

  it("has a way to every section of the sales", () => {
    const ways = entries(consoleNav(owner, everything)).flatMap((e) =>
      (e.tabs ?? [e]).map((p) => p.to),
    );
    for (const { id } of salesSections) {
      expect(ways).toContain(`/console/sales${id === "products" ? "" : `/${id}`}`);
    }
    expect(new Set(ways).size).toBe(ways.length);
  });

  it("shows pages by permission", () => {
    expect(links([])).toEqual(["Overview"]);
    expect(links(["staff.read"])).toEqual(["Overview", "Staff and roles"]);
    expect(links(["staff.read", "audit.read"])).toEqual([
      "Overview",
      "Staff and roles",
      "Audit log",
    ]);
    expect(links(["audit.read", "jobs.read"])).toEqual(["Overview", "Audit log", "Jobs"]);
    expect(links(["nodes.read", "staff.read"])).toEqual([
      "Overview",
      "Servers",
      "Advice",
      "Guard",
      "Updates",
      "Staff and roles",
    ]);
    expect(links(["nodes.read", "hosting.read"])).toEqual([
      "Overview",
      "Projects",
      "Hosting accounts",
      "Domains",
      "Servers",
      "Advice",
      "Guard",
      "Updates",
    ]);
    expect(links(["settings.read"])).toEqual(["Overview", "Settings"]);
    expect(links(["nodes.manage"])).toEqual(["Overview", "Moves"]);
  });

  it("calls an entry of which one page is left by the name of that page", () => {
    const menu = (...permissions: string[]) =>
      names(consoleNav(create(GetCurrentUserResponseSchema, { permissions }), everything));
    expect(menu("sales.read", "nodes.manage", "settings.read")).toEqual([
      "Overview",
      "Moves",
      "Orders and shop",
      "Bills",
      "Products",
      "Numbers",
      "Seller and taxes",
      "Settings",
    ]);
    expect(menu("plans.read", "projects.manage", "jobs.read")).toEqual([
      "Overview",
      "Plans",
      "Abuse reports",
      "Jobs",
    ]);
  });

  it("offers to finish setup to those who can", () => {
    const settingUp = create(GetInstallationResponseSchema, { setupFinished: false });
    expect(links(["settings.read", "settings.manage"], settingUp)).toEqual([
      "Overview",
      "Finish setup",
      "Settings",
    ]);
    expect(links(["settings.read"], settingUp)).toEqual(["Overview", "Settings"]);
  });

  it("shows customers where the profile has them", () => {
    const shared = create(GetInstallationResponseSchema, {
      setupFinished: true,
      features: ["customers"],
    });
    expect(links(["customers.read"], shared)).toEqual(["Overview", "Customers"]);
    expect(links(["customers.read"])).toEqual(["Overview"]);
    expect(links(["plans.read"], shared)).toEqual(["Overview", "Plans"]);
    expect(links(["plans.read"])).toEqual(["Overview"]);
    expect(links(["projects.manage"], shared)).toContain("Abuse reports");
    expect(links(["projects.manage"])).not.toContain("Abuse reports");
    expect(links([], shared)).toEqual(["Overview"]);
  });

  it("shows the support desk to those who answer, with how many wait", () => {
    const helping = create(GetInstallationResponseSchema, {
      setupFinished: true,
      features: ["support", "customers"],
    });
    expect(links(["support.read"], helping)).toEqual(["Overview", "Tickets", "Numbers"]);
    expect(links([], helping)).toEqual(["Overview"]);
    expect(links(["support.read"])).toEqual(["Overview"]);
    const me = create(GetCurrentUserResponseSchema, { permissions: ["support.read"] });
    const menu = entries(consoleNav(me, helping, { tickets: 3 }));
    expect(menu.find((e) => e.label === "Tickets")?.waits).toBe(3);
  });

  it("shows what is sold where something is, to those whose role has it", () => {
    const selling = create(GetInstallationResponseSchema, {
      setupFinished: true,
      features: ["commerce", "customers"],
    });
    expect(links(["sales.read"], selling)).toEqual([
      "Overview",
      "From WHMCS",
      "Orders and shop",
      "Bills",
      "Payments",
      "Not paid",
      "Renewals",
      "Products",
      "Domains",
      "Vouchers",
      "Numbers",
      "Books",
      "Seller",
      "Ways to pay",
      "Taxes",
      "Terms",
    ]);
    expect(links([], selling)).toEqual(["Overview"]);
    expect(links(["sales.read"])).toEqual(["Overview"]);
    // Another firm than the first one sells no domains.
    const me = create(GetCurrentUserResponseSchema, { permissions: ["sales.read"] });
    expect(pages(consoleNav(me, selling, { domains: false }))).not.toContain("Domains");
  });
});

describe("openEntry", () => {
  const menu = consoleNav(owner, everything, { ai: true });
  const at = (path: string, groups = menu) => {
    const { entry, tab } = openEntry(groups, path);
    return [entry?.label, tab?.label];
  };

  it("finds the entry and the tab of an address", () => {
    expect(at("/console")).toEqual(["Overview", undefined]);
    expect(at("/console/sales")).toEqual(["Products and plans", "Products"]);
    expect(at("/console/sales/")).toEqual(["Products and plans", "Products"]);
    expect(at("/console/sales/books")).toEqual(["Numbers", "Books"]);
    expect(at("/console/plans")).toEqual(["Products and plans", "Plans"]);
    expect(at("/console/support/numbers")).toEqual(["Tickets", "Numbers"]);
    expect(at("/console/answers/news")).toEqual(["Help pages and news", "News"]);
    expect(at("/console/account")).toEqual([undefined, undefined]);
  });

  it("finds the entry of a single thing, which is none of the tabs", () => {
    expect(at("/console/support/t1")).toEqual(["Tickets", undefined]);
    expect(at("/console/bills/c1/b1")).toEqual(["Bills", undefined]);
    expect(at("/console/customers/c1")).toEqual(["Customers", undefined]);
    expect(at("/console/moves/from/s1")).toEqual(["Moves", undefined]);
    expect(at("/panel/projects/p1/email")).toEqual(["Projects", undefined]);
  });

  it("knows the first page of a project from its others", () => {
    const own = panelNav(create(GetCurrentUserResponseSchema, { guest: true }), everything, {
      project: "p1",
    });
    expect(at("/panel/projects/p1", own)).toEqual(["Home", undefined]);
    expect(at("/panel/projects/p1/bring", own)).toEqual(["Home", undefined]);
    expect(at("/panel/projects/p1/databases", own)).toEqual(["Apps and databases", "Databases"]);
    expect(at("/panel/projects/p1/nothing", own)).toEqual([undefined, undefined]);
  });
});

describe("the bar of a phone", () => {
  const bar = (groups: NavGroup[]) => barEntries(groups).map((e) => e.label);

  it("has four entries, those first that are wanted most", () => {
    expect(bar(consoleNav(owner, everything, { ai: true }))).toEqual([
      "Overview",
      "Bills",
      "Tickets",
      "Servers",
    ]);
    const anna = create(GetCurrentUserResponseSchema, {
      customers: [{ permissions: ["billing.read"] }],
    });
    const help = { offered: true, tickets: 0, answered: 0 };
    expect(bar(panelNav(anna, everything, { project: "p1", help }))).toEqual([
      "Home",
      "Sites",
      "Email",
      "Help",
    ]);
    expect(bar(panelNav(anna, everything, { help }))).toEqual([
      "Projects",
      "What you have",
      "Bills",
      "Help",
    ]);
  });

  it("is filled up with what there is, in the order of the menu", () => {
    const few = create(GetCurrentUserResponseSchema, { permissions: ["staff.read", "nodes.read"] });
    expect(bar(consoleNav(few, finished))).toEqual(["Overview", "Servers", "Security", "Updates"]);
    expect(bar(consoleNav(undefined, finished))).toEqual(["Overview"]);
  });
});

describe("panelNav", () => {
  const items = (
    features: string[],
    me: MessageInitShape<typeof GetCurrentUserResponseSchema>,
    more: Parameters<typeof panelNav>[2] = {},
  ) =>
    entries(
      panelNav(
        create(GetCurrentUserResponseSchema, me),
        create(GetInstallationResponseSchema, { setupFinished: true, features }),
        more,
      ),
    ).map((e) => (e.waits ? `${e.label} ${e.waits}` : e.label));

  it("is the menu of the project at which somebody looks, with their account below", () => {
    expect(
      items(
        ["commerce"],
        { customers: [{ permissions: ["billing.read", "people.read"] }] },
        { project: "p1" },
      ),
    ).toEqual([
      "Home",
      "Sites",
      "Email",
      "Domains",
      "Apps and databases",
      "Files and access",
      "Backups",
      "Security",
      "What you have",
      "Bills",
      "People",
    ]);
  });

  it("shows customers their projects, people and bills, and nothing of what is to come", () => {
    const customer = (...permissions: string[]) => ({ customers: [{ permissions }] });
    const all = ["commerce", "support", "customers"];
    expect(items(all, customer("hosting.read", "people.read"))).toEqual(["Projects", "People"]);
    expect(items(all, customer("hosting.read"))).toEqual(["Projects"]);
    expect(items(all, { guest: true })).toEqual(["Projects"]);
    // Their domains, as soon as they have one, and only for those who see what is paid for.
    const paying = customer("billing.read");
    expect(items(all, paying)).toEqual(["Projects", "What you have", "Bills"]);
    expect(items(all, paying, { domains: true })).toEqual([
      "Projects",
      "What you have",
      "Registered domains",
      "Bills",
    ]);
    expect(items(all, customer("hosting.read"), { domains: true })).toEqual(["Projects"]);
    // Somebody of the staff who looks as a customer.
    expect(items(all, { ...customer("hosting.read"), look: { id: "l1" } })).toEqual(["Projects"]);
  });

  it("shows help where somebody answers, or has answered", () => {
    const guest = { guest: true };
    const help = (offered: boolean, tickets: number, answered: number) =>
      items([], guest, { help: { offered, tickets, answered } });
    expect(help(true, 0, 0)).toEqual(["Projects", "Help"]);
    expect(help(true, 4, 2)).toEqual(["Projects", "Help 2"]);
    expect(help(false, 1, 0)).toEqual(["Projects", "Help"]);
    expect(help(false, 0, 0)).toEqual(["Projects"]);
    const looks = { ...guest, look: { id: "l1" } };
    expect(items([], looks, { help: { offered: true, tickets: 1, answered: 1 } })).toEqual([
      "Projects",
    ]);
  });
});

describe("a reseller's sections", () => {
  const rosa = create(GetCurrentUserResponseSchema, {
    customers: [{ customerId: "agency", name: "Rosas Agency", reseller: true }],
  });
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
    ]);
    expect(names(resellerNav(side()))).toEqual(["Overview", "What is your own"]);
    expect(names(resellerNav(side("brands.manage")))).toContain("Name and look");
    expect(names(resellerNav(side("programs.manage")))).toContain("Programs");
    expect(names(resellerNav(side("support.read")))).not.toContain("Tickets");
    expect(entries(resellerNav(side("support.read"), true, 2))).toContainEqual(
      expect.objectContaining({ label: "Tickets", waits: 2 }),
    );
  });

  it("have what is sold for one who sells here, or could", () => {
    const sells = pages(resellerNav(side("sales.read"), true, 0, true));
    expect(sells).toEqual(expect.arrayContaining(["Orders and shop", "Products", "Books"]));
    // These two are the host's alone.
    expect(sells).not.toContain("Domains");
    expect(sells).not.toContain("From WHMCS");
    expect(names(resellerNav(side("customers.read"), true))).not.toContain("Bills");
    // Before they begin, there is one way, to the page on which they do.
    expect(names(resellerNav(side("plans.read"), true, 0, "begin"))).toEqual([
      "Overview",
      "Sell here",
      "Plans",
      "What is your own",
    ]);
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
