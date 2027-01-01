// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  BackupService,
  CustomerService,
  FindService,
  GetInstallationResponseSchema,
  HostingService,
  MonitorService,
  NeedService,
  NodeRole,
  NodeService,
  NodeStatus,
  NumbersService,
  PlanService,
  SetupService,
  SupportNumbersService,
  TeamService,
} from "@innkeeper/api";
import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { Beginning } from "./Beginning.tsx";
import { HostDay } from "./HostDay.tsx";

const euro = (units: number) => ({ units: BigInt(units), currency: "EUR", decimals: 2 });
const first = (month: number) => timestampFromDate(new Date(Date.UTC(2026, month - 1, 1)));
const all = [
  "customers.read",
  "customers.manage",
  "projects.read",
  "nodes.read",
  "sales.read",
  "support.read",
  "support.answer",
];

interface World {
  permissions?: string[];
  features?: string[];
  /** Nothing is there yet. */
  empty?: boolean;
  email?: boolean;
  place?: boolean;
}

/** A host with two servers, of which one is silent, and with customers, sales and support. */
function api({
  permissions = all,
  features = ["customers", "commerce"],
  empty = false,
  email = true,
  place = true,
}: World = {}) {
  const asked: string[] = [];
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, { user: { name: "Jonas Falk" }, role: "owner", permissions });
    service(SetupService, {
      getInstallation: () =>
        create(GetInstallationResponseSchema, { setupFinished: true, features }),
      getSetup: () => ({
        setup: { answers: { email: email ? { host: "relay.example" } : undefined } },
      }),
    });
    service(NeedService, { listNeeds: () => ({}) });
    service(NodeService, {
      listNodes: () => ({
        nodes: [
          { id: "n1", name: "fra-1", roles: [NodeRole.WEB], status: NodeStatus.ONLINE },
          { id: "n2", name: "fra-2", status: NodeStatus.OFFLINE },
          { id: "n3", name: "old", status: NodeStatus.REMOVED },
        ],
      }),
    });
    service(MonitorService, {
      listServerLoads: () => ({
        servers: ["n1", "n2"].map((nodeId) => ({
          nodeId,
          projects: 96,
          cpu: 0.34,
          state: {
            memoryTotal: 100n,
            memoryUsed: 58n,
            disks: [{ path: "/", sizeBytes: 100n, usedBytes: 88n }],
          },
        })),
      }),
    });
    service(BackupService, {
      listBackupProblems: () => ({ hasPlace: place, projects: 231, problems: [] }),
      getOwnBackup: () => ({}),
    });
    service(NumbersService, {
      readNumbers: () => {
        asked.push("numbers");
        return {
          currencies: [
            { currency: "CHF", customers: 1, monthly: { ...euro(1), currency: "CHF" } },
            {
              currency: "EUR",
              customers: 200,
              monthly: euro(648000),
              months: [
                { month: first(11), monthly: euro(627000), received: euro(600000) },
                {
                  month: first(12),
                  monthly: euro(648000),
                  received: euro(635040),
                  change: { customersNew: 12, customersLeft: 3 },
                },
              ],
              owed: [{ lateFrom: 1, bills: 3, owed: euro(18600) }],
            },
          ],
        };
      },
    });
    service(SupportNumbersService, {
      readSupportNumbers: () => ({
        months: [{ month: first(12), answered: 40, halfAnswered: 4080 }],
      }),
    });
    service(CustomerService, {
      listCustomers: () => ({
        customers: empty
          ? []
          : [
              { id: "c1", name: "Annas Bakery", createdAt: first(1) },
              { id: "c2", name: "Studio Kern", createdAt: first(11) },
            ],
      }),
    });
    service(FindService, {
      glanceAtCustomers: () => ({
        customers: [{ customerId: "c2", plans: ["Large"], projects: 1, domains: 4 }],
      }),
    });
    service(HostingService, { listAccounts: () => ({ accounts: empty ? [] : [{ id: "p1" }] }) });
    service(PlanService, { listPlans: () => ({ plans: empty ? [] : [{ id: "p" }] }) });
    service(TeamService, {
      listMembers: () => ({ members: [{ role: "owner" }, { role: "support" }] }),
      listInvitations: () => ({ invitations: [] }),
    });
  });
  return { asked, transport };
}

describe("the overview", () => {
  it("has the numbers, the servers, what came in and who is new", async () => {
    const { transport } = api();
    const { container } = renderWithApi(<HostDay />, transport);
    const income = await screen.findByRole("region", { name: "Comes in each month" });
    expect(income).toHaveTextContent("€6,480.00€210.00 more than at the end of November");
    expect(screen.getByRole("link", { name: "Comes in each month" })).toHaveAttribute(
      "href",
      "/console/sales/numbers",
    );
    expect(screen.getByRole("region", { name: "New customers in December" })).toHaveTextContent(
      "12Three have left",
    );
    expect(screen.getByRole("region", { name: "Not paid yet" })).toHaveTextContent(
      "€186.00Three bills, and all are late",
    );
    expect(
      await screen.findByRole("region", { name: "Half have an answer within" }),
    ).toHaveTextContent("68 minutes");
    expect(await screen.findByText(/^231 projects are backed up every night, and/)).toBeVisible();
    expect(screen.getByRole("heading", { name: "Paid, month by month" })).toBeVisible();
    const fresh = screen.getByRole("list", { name: "New here" });
    const rows = within(fresh).getAllByRole("listitem");
    expect(rows.map((r) => within(r).getByRole("link").textContent)).toEqual([
      "Studio Kern",
      "Annas Bakery",
    ]);
    expect(await within(fresh).findByText("Large, and four domains")).toBeVisible();
    expect(screen.getByRole("link", { name: "Write to a customer" })).toHaveAttribute(
      "href",
      "/console/support?write=true",
    );
    expect(screen.getByRole("link", { name: "New customer" })).toBeVisible();
    await expectAccessible(container);
  });

  it("says nothing of now about a server that is silent", async () => {
    renderWithApi(<HostDay />, api().transport);
    const table = await screen.findByRole("table", { name: "" });
    const row = (name: string) => within(table).getByRole("row", { name: new RegExp(`^${name}`) });
    expect(await within(row("fra-1")).findByText("88%")).toBeVisible();
    expect(row("fra-1")).toHaveTextContent("fra-196 projects34%58%88%");
    expect(row("fra-2")).toHaveTextContent("fra-2Does not answerNot knownNot knownNot known");
    expect(within(table).queryByText("old")).toBeNull();
  });

  it("asks for nothing, and shows nothing, that a role may not read", async () => {
    const { asked, transport } = api({ permissions: ["support.read"] });
    renderWithApi(<HostDay />, transport);
    expect(await screen.findByRole("region", { name: "Half have an answer within" })).toBeVisible();
    for (const name of ["Servers", "New here", "Paid, month by month"]) {
      expect(screen.queryByRole("heading", { name })).toBeNull();
    }
    expect(screen.queryByRole("link", { name: /New customer|Write to/ })).toBeNull();
    expect(asked).toEqual([]);
  });

  it("does without customers where there are none to have", async () => {
    renderWithApi(<HostDay />, api({ features: [] }).transport);
    expect(await screen.findByRole("heading", { name: "Servers" })).toBeVisible();
    expect(screen.queryByText("New here")).toBeNull();
    expect(screen.queryByRole("link", { name: "New customer" })).toBeNull();
    expect(screen.queryByRole("region", { name: "Comes in each month" })).toBeNull();
  });
});

describe("what is left of the beginning", () => {
  const settles = [...all, "settings.read", "hosting.read", "plans.read", "staff.read"];

  it("is one thing at a time, with a way to all", async () => {
    const { container } = renderWithApi(
      <Beginning />,
      api({ permissions: settles, empty: true, email: false, place: false }).transport,
    );
    expect(
      await screen.findByRole("heading", { name: "Five things are left of the beginning" }),
    ).toBeVisible();
    const left = screen.getByRole("list", { name: "What is left" });
    expect(within(left).getAllByRole("listitem")).toHaveLength(1);
    expect(left).toHaveTextContent("It has no address, and is reached through an SSH tunnel.");
    expect(screen.getByText("Two of seven are done")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Show all of them" }));
    expect(
      within(left)
        .getAllByRole("link")
        .map((l) => l.getAttribute("aria-label")),
    ).toEqual([
      "Do it: Give the panel a domain of its own",
      "Do it: Make your plans",
      "Do it: Create a hosting account",
      "Do it: Let Innkeeper write emails",
      "Do it: Choose a place for backups",
    ]);
    await expectAccessible(container);
  });

  it("speaks of a project where nobody has customers, and of no plans", async () => {
    renderWithApi(
      <Beginning />,
      api({ permissions: ["hosting.read", "plans.read"], features: [], empty: true }).transport,
    );
    expect(await screen.findByRole("link", { name: "Do it: Make a project" })).toHaveAttribute(
      "href",
      "/panel",
    );
    expect(screen.getByRole("heading")).toHaveTextContent("One thing is left of the beginning");
  });

  it("goes away with the last step, and is not there for whoever has nothing to set up", async () => {
    const done = renderWithApi(
      <>
        <Beginning />
        <HostDay />
      </>,
      api({ permissions: all }).transport,
    );
    await screen.findByText("Studio Kern");
    expect(screen.queryByText(/left of the beginning/)).toBeNull();
    done.unmount();
  });
});
