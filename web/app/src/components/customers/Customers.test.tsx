// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AccountState,
  CurrentLookSchema,
  CustomerSchema,
  CustomerService,
  DeskService,
  FindService,
  GetInstallationResponseSchema,
  HostingService,
  ListAccountsResponseSchema,
  ListCustomersResponseSchema,
  MonitorService,
  PeopleService,
  PlanService,
  SetupService,
  SiteService,
  SiteState,
  TicketState,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { Customers } from "./Customers.tsx";
import { LookBar } from "./LookBar.tsx";
import { LookIn } from "./LookIn.tsx";
import { OneCustomer } from "./one/OneCustomer.tsx";
import { PartOfCustomer } from "./one/Part.tsx";

const limits = { cpuPercent: 100, memoryBytes: 1n << 30n, processes: 100 };

const permissions = [
  "customers.read",
  "customers.manage",
  "projects.manage",
  "people.manage",
  "support.read",
  "support.answer",
  "plans.read",
];
const days = (n: number) => timestampFromDate(new Date(Date.now() - n * 86_400_000));
const euro = (units: number) => ({ units: BigInt(units), currency: "EUR", decimals: 2 });

interface World {
  projects?: number;
  isNew?: boolean;
  without?: string[];
  note?: string;
  /** Why no project can be made. */
  full?: string;
}

function server(calls: unknown[], world: World = {}) {
  const { projects = 1, isNew = false, without = [], full } = world;
  let note = { text: world.note ?? "", name: "Mara", at: days(3) };
  let removed = "";
  let newUntil = isNew ? timestampFromDate(new Date("2027-01-25T10:00:00Z")) : undefined;
  return createRouterTransport(({ service }) => {
    signedIn(service, {
      role: "owner",
      permissions: permissions.filter((p) => !without.includes(p)),
    });
    service(SetupService, {
      getInstallation: () => create(GetInstallationResponseSchema, { features: ["customers"] }),
    });
    service(FindService, {
      glanceAtCustomers: () => ({
        customers: [
          {
            customerId: "c1",
            plans: ["Medium"],
            projects,
            sites: 2,
            down: 1,
            downSince: days(0),
            waiting: 1,
            waitingSince: days(0),
            monthly: [euro(1200)],
          },
          { customerId: "c2", projects: 2, sites: 9, suspended: 2, monthly: [euro(600)] },
        ],
      }),
    });
    service(DeskService, {
      listTickets: (req) => ({
        tickets:
          req.customerId === "c1"
            ? [
                { id: "t2", number: "2043", subject: "A second address", state: TicketState.OPEN },
                { id: "t1", number: "1987", subject: "No mail", state: TicketState.CLOSED },
              ]
            : [],
      }),
    });
    service(SiteService, {
      listSites: (req) => ({
        sites: [
          {
            id: "s1",
            projectId: req.projectId,
            name: "shop",
            state: SiteState.FAILED,
            domains: [{ name: "shop.example", primary: true }],
          },
        ],
      }),
    });
    service(MonitorService, {
      listSiteTraffic: () => ({}),
      listPageViews: () => ({}),
    });
    service(PlanService, {
      listPlans: () => ({
        plans: [
          { id: "p0", name: "Small" },
          { id: "p1", name: "Medium" },
        ],
      }),
    });
    service(CustomerService, {
      readCustomerNote: () => ({ note }),
      saveCustomerNote: (req) => {
        calls.push({ note: req.text, id: req.customerId });
        note = { ...note, text: req.text };
        return {};
      },
      listCustomers: () =>
        create(ListCustomersResponseSchema, {
          customers: [
            {
              id: "c1",
              name: "Annas Bakery",
              projects,
              people: 2,
              owners: ["Anna", "Mia"],
              newUntil,
              createdAt: days(3),
            },
            { id: "c2", name: "Berts Bikes", projects: 2, people: 0, createdAt: days(400) },
          ].filter((c) => c.id !== removed),
        }),
      createCustomer: (req) => {
        calls.push({ name: req.name, owner: req.ownerEmail });
        if (req.name === "Berts Bikes")
          throw new ConnectError("another customer has this name", Code.AlreadyExists);
        return { customer: { id: "c3", name: req.name }, invitation: { email: req.ownerEmail } };
      },
      renameCustomer: (req) => {
        calls.push({ rename: req.id, name: req.name });
        return {};
      },
      setCustomerKnown: (req) => {
        calls.push({ known: req.known, id: req.id });
        newUntil = req.known ? undefined : timestampFromDate(new Date("2027-02-10T10:00:00Z"));
        return {};
      },
      beginLook: (req) => {
        calls.push({ look: req.customerId, reason: req.reason });
        return { look: { id: "l1" } };
      },
      endLook: (req) => {
        calls.push({ ended: req.id });
        throw new ConnectError("it is over", Code.Unavailable);
      },
      moveProject: (req) => {
        calls.push({ move: req.projectId, to: req.customerId });
        return {};
      },
      removeCustomer: (req) => {
        removed = req.id;
        calls.push({ remove: req.id });
        return {};
      },
    });
    service(PeopleService, { listPeople: () => ({}), listLooks: () => ({}) });
    service(HostingService, {
      listAccounts: () =>
        create(ListAccountsResponseSchema, {
          accounts: [
            { id: "p1", name: "shop", customerId: "c1", state: AccountState.READY, limits },
            { id: "p2", name: "mine", state: AccountState.READY, limits },
            { id: "p3", name: "bikes", customerId: "c2", customerName: "Berts Bikes", limits },
          ],
        }),
      createAccount: (req) => {
        calls.push({ project: req.name, for: req.customerId, plan: req.planId });
        if (full) throw new ConnectError(full, Code.FailedPrecondition);
        return {};
      },
    });
  });
}

const one = (calls: unknown[], world?: World) =>
  renderWithApi(
    <StepUpProvider>
      <OneCustomer id="c1" myId="me" />
    </StepUpProvider>,
    server(calls, world),
  );

const open = async (name: RegExp | string) =>
  fireEvent.click(await screen.findByRole("button", { name }));

describe("the list of customers", () => {
  const list = (calls: unknown[] = [], world?: World) =>
    renderWithApi(
      <StepUpProvider>
        <Customers />
      </StepUpProvider>,
      server(calls, world),
    );
  const names = () =>
    within(screen.getByRole("table", { name: "Customers" }))
      .getAllByRole("rowheader")
      .map((h) => within(h).getByRole("link").textContent);

  it("says of each what they have and pay, and what needs somebody", async () => {
    const { container } = list();
    const table = await screen.findByRole("table", { name: "Customers" });
    await within(table).findByText("A site does not work");
    const [, anna, bert] = within(table).getAllByRole("row");
    expect(anna).toHaveTextContent(/^ABAnnas Bakery.?Anna.*Medium2.*A site does not work$/);
    expect(bert).toHaveTextContent(
      /Nobody has accepted yet.*Two projects without a plan9.*Stands still/,
    );
    expect(screen.getByText("Two. Together, they pay €18.00 a month.")).toBeVisible();
    await expectAccessible(container);
  });

  it("is sorted by what one clicks, and has only some where one wants", async () => {
    list();
    await screen.findByText("A site does not work");
    expect(names()).toEqual(["Annas Bakery", "Berts Bikes"]);
    fireEvent.click(screen.getByRole("button", { name: "Sites" }));
    expect(names()).toEqual(["Berts Bikes", "Annas Bakery"]);
    fireEvent.click(screen.getByRole("button", { name: "Sites" }));
    expect(names()).toEqual(["Annas Bakery", "Berts Bikes"]);
    expect(screen.getByRole("columnheader", { name: /^Sites/ })).toHaveAttribute(
      "aria-sort",
      "descending",
    );
    fireEvent.click(screen.getByRole("radio", { name: /^Stand still/ }));
    expect(names()).toEqual(["Berts Bikes"]);
    fireEvent.click(screen.getByRole("radio", { name: /^All/ }));
    fireEvent.change(screen.getByLabelText("Find a customer"), { target: { value: "mia" } });
    expect(names()).toEqual(["Annas Bakery"]);
    fireEvent.change(screen.getByLabelText("Find a customer"), { target: { value: "xyz" } });
    expect(screen.getByText("None of the customers is like that.")).toBeVisible();
  });

  const fill = async (name: string, project?: string) => {
    const window = await screen.findByRole("dialog");
    fireEvent.change(within(window).getByLabelText("Name"), { target: { value: name } });
    fireEvent.change(within(window).getByLabelText("Owner's email address"), {
      target: { value: "carla@example.com" },
    });
    if (project) fireEvent.click(await within(window).findByRole("radio", { name: project }));
    return window;
  };

  it("adds one with their owner's address, and with nothing else", async () => {
    const calls: unknown[] = [];
    list(calls);
    await open("New customer");
    const window = await fill("Berts Bikes");
    fireEvent.click(within(window).getByRole("button", { name: "Add customer" }));
    expect(await screen.findByText(/Another customer has this name/)).toBeInTheDocument();
    await fill("Carlas Cafe");
    await expectAccessible();
    fireEvent.click(within(window).getByRole("button", { name: "Add customer" }));
    expect(await screen.findByRole("dialog", { name: "Carlas Cafe is here" })).toBeVisible();
    expect(screen.getByText(/An email with a link goes to/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Their page" })).toHaveAttribute(
      "href",
      "/console/customers/c3",
    );
    expect(calls.slice(1)).toEqual([{ name: "Carlas Cafe", owner: "carla@example.com" }]);
  });

  it("makes their first project, too, with a name out of theirs", async () => {
    const calls: unknown[] = [];
    list(calls);
    await open("New customer");
    const window = await fill("Carlas Cafe", "With a project, Medium");
    expect(within(window).getByLabelText("The project's name")).toHaveValue("carlascafe");
    fireEvent.click(within(window).getByRole("button", { name: "Add customer" }));
    await screen.findByRole("dialog", { name: "Carlas Cafe is here" });
    expect(calls.at(-1)).toEqual({ project: "carlascafe", for: "c3", plan: "p1" });
  });

  it("says that the customer is there, and their project is not", async () => {
    list([], { full: "no server has room" });
    await open("New customer");
    const window = await fill("Carlas Cafe", "With a project, Small");
    fireEvent.click(within(window).getByRole("button", { name: "Add customer" }));
    expect(await screen.findByText("Their project could not be made")).toBeVisible();
    expect(screen.getByText(/No server has room.*You can make it on their page/)).toBeVisible();
  });

  it("adds nobody where that is not for the role", async () => {
    list([], { without: ["customers.manage"] });
    await screen.findByText("A site does not work");
    expect(screen.queryByRole("button", { name: "New customer" })).toBeNull();
  });
});

describe("the page of one customer", () => {
  it("says what needs somebody first, then what is theirs", async () => {
    const { container } = one([]);
    const lamp = await screen.findByRole("region", { name: "Needs you" });
    await within(lamp).findByText("They wait for an answer");
    expect(lamp).toHaveTextContent(/One of their sites does not work.*Look at it/);
    expect(lamp).toHaveTextContent(/They wait for an answer.*“A second address”.*Answer/);
    expect(within(lamp).getByRole("link", { name: "Answer" })).toHaveAttribute(
      "href",
      "/console/support/t2",
    );
    expect(screen.getByText(/Anna and Mia decide there\.$/)).toBeVisible();
    const projects = screen.getByRole("list", { name: "Projects" });
    expect(within(projects).getByRole("link", { name: "shop" })).toHaveAttribute(
      "href",
      "/panel/projects/p1",
    );
    expect(await within(projects).findByRole("link", { name: "shop.example" })).toBeVisible();
    expect(within(projects).getByText("Does not work")).toBeVisible();
    const asked = screen.getByRole("list", { name: "What they asked" });
    expect(within(asked).getAllByRole("listitem")).toHaveLength(2);
    expect(screen.getAllByRole("link", { name: "Write to them" })[0]).toHaveAttribute(
      "href",
      "/console/support?to=c1",
    );
    await expectAccessible(container);
  });

  it("has a note for whoever looks after them", async () => {
    const calls: unknown[] = [];
    one(calls);
    expect(await screen.findByText(/^Nothing is written here yet/)).toBeVisible();
    await open("Write a note");
    const field = screen.getByLabelText("What should everybody know who writes to them?");
    expect(field).toHaveAccessibleDescription(/may ask what you keep about them/);
    fireEvent.change(field, { target: { value: "On the phone in the morning" } });
    await open("Keep it");
    expect(await screen.findByRole("button", { name: "Change it" })).toBeVisible();
    expect(screen.getByText("On the phone in the morning")).toBeVisible();
    expect(screen.getByText(/^Mara, on /)).toBeVisible();
    expect(calls).toEqual([{ note: "On the phone in the morning", id: "c1" }]);
  });

  it("lets those read the note who answer nobody, and shows it to no others", async () => {
    const reads = one([], { note: "Calls back", without: ["support.answer"] });
    expect(await screen.findByText("Calls back")).toBeVisible();
    expect(screen.queryByRole("button", { name: /note|Change it/ })).toBeNull();
    reads.unmount();
    one([], { note: "Calls back", without: ["support.read", "support.answer"] });
    await screen.findByRole("list", { name: "Projects" });
    expect(screen.queryByText("Calls back")).toBeNull();
    expect(screen.queryByText("Only for you")).toBeNull();
    expect(screen.queryByText("What they asked")).toBeNull();
  });

  it("says who is new and until when, and lets the staff say that they know them", async () => {
    const calls: unknown[] = [];
    one(calls, { isNew: true });
    expect(await screen.findByText(/^Until January 25, 2027, or until you say/)).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Look closer/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "30 days from today" }));
    expect(await screen.findByText(/^Until February 10, 2027, or until you say/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "We know them" }));
    await open(/^Look closer for 30 days/);
    await open("Treat as new");
    expect(await screen.findByText(/^Until February 10, 2027/)).toBeVisible();
    expect(calls).toEqual([
      { known: false, id: "c1" },
      { known: true, id: "c1" },
      { known: false, id: "c1" },
    ]);
  });

  it("shows those who may change nothing who is new, without buttons", async () => {
    one([], { isNew: true, without: ["customers.manage"] });
    expect(await screen.findByText(/^Until January 25, 2027/)).toBeVisible();
    expect(screen.queryByRole("button", { name: /We know|30 days|Their name|Remove/ })).toBeNull();
  });

  it("removes only a customer without projects", async () => {
    const calls: unknown[] = [];
    one(calls, { projects: 0 });
    await open(/^Remove this customer/);
    await open("Remove customer");
    await open("Remove Annas Bakery");
    await waitFor(() => expect(calls).toEqual([{ remove: "c1" }]));
    // The list no longer has the customer.
    expect(await screen.findByText(/This customer does not exist/)).toBeInTheDocument();
  });

  it("keeps one that has some, and renames it", async () => {
    const calls: unknown[] = [];
    one(calls);
    await open(/^Remove this customer/);
    expect(screen.getByText(/It still has projects/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove customer" })).not.toBeInTheDocument();
    await open(/^Their name/);
    fireEvent.change(screen.getByLabelText("The customer's name"), { target: { value: "Annas" } });
    await open("Save name");
    await waitFor(() => expect(calls).toEqual([{ rename: "c1", name: "Annas" }]));
  });

  it("has a page for each part, such as their projects", async () => {
    const calls: unknown[] = [];
    renderWithApi(
      <StepUpProvider>
        <PartOfCustomer id="c1" part="projects" myId="me" />
      </StepUpProvider>,
      server(calls),
    );
    const list = await screen.findByRole("list", { name: "Projects" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(1);
    expect(screen.getByRole("link", { name: "Annas Bakery" })).toHaveAttribute(
      "href",
      "/console/customers/c1",
    );

    await waitFor(() => expect(screen.getByLabelText("Plan")).toHaveValue("p0"));
    fireEvent.change(screen.getByLabelText("New project"), { target: { value: "Bad name" } });
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    expect(calls).toEqual([]);
    fireEvent.change(screen.getByLabelText("New project"), { target: { value: "blog" } });
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    await waitFor(() => expect(calls).toEqual([{ project: "blog", for: "c1", plan: "p0" }]));

    fireEvent.change(screen.getByLabelText("A project that is there already"), {
      target: { value: "p3" },
    });
    expect(screen.getByRole("option", { name: "bikes, of Berts Bikes" })).toBeInTheDocument();
    expect(screen.getByText(/SSH keys stay/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Give it to Annas Bakery" }));
    await waitFor(() => expect(calls.at(-1)).toEqual({ move: "p3", to: "c1" }));

    fireEvent.click(screen.getByRole("button", { name: "Move shop" }));
    const form = screen.getByRole("form", { name: "Move shop" });
    fireEvent.change(within(form).getByLabelText("To"), { target: { value: "c2" } });
    fireEvent.click(within(form).getByRole("button", { name: "Move shop" }));
    await waitFor(() => expect(calls.at(-1)).toEqual({ move: "p1", to: "c2" }));
  });

  it("says so where a part is not for the role", async () => {
    renderWithApi(
      <StepUpProvider>
        <PartOfCustomer id="c1" part="programs" myId="me" />
      </StepUpProvider>,
      server([]),
    );
    expect(await screen.findByText("Your role does not include this.")).toBeVisible();
  });
});

describe("Looking as a customer", () => {
  it("asks for a reason, and says whose panel it is until one leaves", async () => {
    const calls: unknown[] = [];
    const entered = vi.fn();
    const { unmount } = renderWithApi(
      <LookIn
        customer={create(CustomerSchema, { id: "c1", name: "Annas Bakery" })}
        onEnter={entered}
      />,
      server(calls),
    );
    await open("See what they see");
    await expectAccessible();
    fireEvent.change(await screen.findByLabelText(/^Why do you look/), {
      target: { value: "You asked" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Look" }));
    await waitFor(() => expect(entered).toHaveBeenCalledTimes(1));
    expect(entered.mock.calls[0]).toEqual([expect.objectContaining({ id: "l1" }), "c1"]);
    unmount();

    const left = vi.fn();
    renderWithApi(
      <LookBar
        look={create(CurrentLookSchema, { id: "l1", customerName: "Annas Bakery" })}
        onLeave={left}
      />,
      server(calls),
    );
    expect(await screen.findByText(/You see the panel as/)).toHaveTextContent("Annas Bakery");
    fireEvent.click(screen.getByRole("button", { name: "Back to the console" }));
    // Also if the control plane does not answer.
    await waitFor(() => expect(left).toHaveBeenCalled());
    expect(calls).toEqual([{ look: "c1", reason: "You asked" }, { ended: "l1" }]);
  });
});
