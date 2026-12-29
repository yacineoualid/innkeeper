// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AccountState,
  CurrentLookSchema,
  CustomerSchema,
  CustomerService,
  HostingService,
  ListAccountsResponseSchema,
  ListCustomersResponseSchema,
  PeopleService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { renderWithApi } from "../test-utils.tsx";
import { CustomerList } from "./CustomerList.tsx";
import { CustomerPage } from "./CustomerPage.tsx";
import { LookAs } from "./LookAs.tsx";
import { LookBar } from "./LookBar.tsx";

const limits = { cpuPercent: 100, memoryBytes: 1n << 30n, processes: 100 };

function server(calls: unknown[], projects = 1, isNew = false) {
  let removed = "";
  let newUntil = isNew ? timestampFromDate(new Date("2027-01-25T10:00:00Z")) : undefined;
  return createRouterTransport(({ service }) => {
    service(CustomerService, {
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
            },
            { id: "c2", name: "Berts Bikes", projects: 2, people: 0 },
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
        calls.push({ project: req.name, for: req.customerId });
        return {};
      },
    });
  });
}

function page(calls: unknown[], projects?: number, isNew?: boolean, canManage = true) {
  renderWithApi(
    <StepUpProvider>
      <CustomerPage
        id="c1"
        canManage={canManage}
        canManagePeople
        canManagePrograms={false}
        canManageProjects
        canManageBrands
        myId="me"
      />
    </StepUpProvider>,
    server(calls, projects, isNew),
  );
}

describe("CustomerList", () => {
  it("lists customers, and adds one with its owner's address", async () => {
    const calls: unknown[] = [];
    renderWithApi(
      <StepUpProvider>
        <CustomerList canManage />
      </StepUpProvider>,
      server(calls),
    );
    expect(await screen.findByText("1 project · 2 people · Owners: Anna, Mia")).toBeInTheDocument();
    expect(screen.getByText("2 projects · 0 people · No owner yet")).toBeInTheDocument();
    const add = (name: string) => {
      fireEvent.change(screen.getByLabelText("Name"), { target: { value: name } });
      fireEvent.change(screen.getByLabelText("Owner's email address"), {
        target: { value: "carla@example.com" },
      });
      fireEvent.click(screen.getByRole("button", { name: "Add customer" }));
    };
    add("Berts Bikes");
    expect(await screen.findByText(/Another customer has this name/)).toBeInTheDocument();
    add("Carlas Cafe");
    expect(await screen.findByText(/An email with a link goes to/)).toBeInTheDocument();
    expect(calls.at(-1)).toEqual({ name: "Carlas Cafe", owner: "carla@example.com" });
  });
});

describe("CustomerPage", () => {
  it("says who is new and until when, and lets the staff say that they know them", async () => {
    const calls: unknown[] = [];
    page(calls, 1, true);
    expect(await screen.findByText(/^Until January 25, 2027, or until you say/)).toBeVisible();
    expect(screen.queryByRole("button", { name: "Treat as new" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "30 days from today" }));
    expect(await screen.findByText(/^Until February 10, 2027, or until you say/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "We know them" }));
    fireEvent.click(await screen.findByRole("button", { name: "Treat as new" }));
    expect(await screen.findByText(/^Until February 10, 2027/)).toBeVisible();
    expect(calls).toEqual([
      { known: false, id: "c1" },
      { known: true, id: "c1" },
      { known: false, id: "c1" },
    ]);
  });

  it("shows those who may change nothing who is new, without buttons", async () => {
    page([], 1, true, false);
    expect(await screen.findByText(/^Until January 25, 2027/)).toBeVisible();
    expect(screen.queryByRole("button", { name: /We know|30 days/ })).toBeNull();
  });

  it("shows the customer's own projects, makes one and moves some", async () => {
    const calls: unknown[] = [];
    page(calls);
    const list = await screen.findByRole("list", { name: "Projects" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(1);

    fireEvent.change(screen.getByLabelText("New project"), { target: { value: "Bad name" } });
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    expect(calls).toEqual([]);
    fireEvent.change(screen.getByLabelText("New project"), { target: { value: "blog" } });
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    await waitFor(() => expect(calls).toEqual([{ project: "blog", for: "c1" }]));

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

  it("removes only a customer without projects", async () => {
    const calls: unknown[] = [];
    page(calls, 0);
    fireEvent.click(await screen.findByRole("button", { name: "Remove customer" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove Annas Bakery" }));
    await waitFor(() => expect(calls).toEqual([{ remove: "c1" }]));
    // The list no longer has the customer.
    expect(await screen.findByText(/This customer does not exist/)).toBeInTheDocument();
  });

  it("keeps one that has some, and renames it", async () => {
    const calls: unknown[] = [];
    page(calls);
    expect(await screen.findByText(/It still has projects/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove customer" })).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("The customer's name"), { target: { value: "Annas" } });
    fireEvent.click(screen.getByRole("button", { name: "Save name" }));
    await waitFor(() => expect(calls).toEqual([{ rename: "c1", name: "Annas" }]));
  });
});

describe("Looking as a customer", () => {
  it("asks for a reason, and says whose panel it is until one leaves", async () => {
    const calls: unknown[] = [];
    const entered = vi.fn();
    const { unmount } = renderWithApi(
      <LookAs
        customer={create(CustomerSchema, { id: "c1", name: "Annas Bakery" })}
        onEnter={entered}
      />,
      server(calls),
    );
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
