// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  BesideService,
  CustomerService,
  DeskService,
  type GetCurrentUserResponseSchema,
  HelpService,
  HostingService,
  type ListTicketsRequest,
  type PassTicketOnRequest,
  ReadTicketResponseSchema,
  type SaveSavedAnswerRequest,
  SetupService,
  type TakeTicketRequest,
  TicketMessageKind,
  type TicketSchema,
  TicketState,
  TicketTopic,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it } from "vitest";
import { useCurrentUser } from "../../lib/session.ts";
import { Feature } from "../../lib/setup.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { deskWorker, expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { Desk } from "./Desk.tsx";
import { DeskTicket } from "./DeskTicket.tsx";
import { Question } from "./own/Question.tsx";
import { SavedAnswers } from "./Saved.tsx";

type Me = MessageInitShape<typeof GetCurrentUserResponseSchema>;
type Fields = MessageInitShape<typeof TicketSchema>;
type Read = MessageInitShape<typeof ReadTicketResponseSchema>;

const day = (n: number) => timestampFromMs(Date.UTC(2027, 0, n, 12));

const rosa: Me = {
  user: { id: "rosa", name: "Rosa" },
  customers: [
    {
      customerId: "agency",
      name: "Rosas Agency",
      role: "owner",
      reseller: true,
      resellerPermissions: ["support.read", "support.answer", "customers.read"],
    },
  ],
};
const olive: Me = {
  user: { id: "olive", name: "Olive" },
  role: "owner",
  permissions: deskWorker,
};

const carls: Fields = {
  id: "t1",
  number: "T-1",
  subject: "It is slow",
  topic: TicketTopic.TROUBLE,
  state: TicketState.OPEN,
  customerId: "cafe",
  customerName: "Carls Cafe",
  askedBy: "Carl",
  resellerId: "agency",
  resellerName: "Rosas Agency",
  since: day(5),
  createdAt: day(4),
  changedAt: day(5),
};

/** As in the console, which shows nothing before it knows who is there. */
const Known = ({ children }: { children: ReactNode }) => (useCurrentUser().data ? children : null);

function show(ui: ReactNode, { me = rosa, more = {} }: { me?: Me; more?: Read } = {}) {
  const asked = {
    lists: [] as ListTicketsRequest[],
    counts: [] as string[],
    saved: [] as SaveSavedAnswerRequest[],
    answersOf: [] as string[],
    customersOf: [] as string[],
    passed: [] as PassTicketOnRequest[],
    taken: [] as TakeTicketRequest[],
  };
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, me);
    service(SetupService, {
      getInstallation: () => ({ features: [Feature.Support, Feature.Resellers] }),
    });
    service(DeskService, {
      countTickets: (r) => {
        asked.counts.push(r.resellerId);
        return { open: 1 };
      },
      listTickets: (r) => {
        asked.lists.push(r);
        return { tickets: r.ofResellers || r.resellerId ? [carls] : [] };
      },
      readTicket: () =>
        create(ReadTicketResponseSchema, {
          ticket: carls,
          messages: [
            {
              id: "m1",
              kind: TicketMessageKind.CUSTOMER,
              name: "Carl",
              text: "It takes long.\nSince Monday.",
              at: day(4),
            },
          ],
          takers: [
            { userId: "max", name: "Max" },
            { userId: "rosa", name: "Rosa" },
          ],
          ...more,
        } as Read),
      passTicketOn: (r) => {
        asked.passed.push(r);
        return { id: "t2", number: "T-2" };
      },
      takeTicket: (r) => {
        asked.taken.push(r);
        return {};
      },
    });
    service(BesideService, {
      readBeside: () => ({}),
      listSavedAnswers: (r) => {
        asked.answersOf.push(r.resellerId);
        return {};
      },
      saveSavedAnswer: (r) => {
        asked.saved.push(r);
        return { id: "a1" };
      },
    });
    service(CustomerService, {
      listCustomers: (r) => {
        asked.customersOf.push(r.resellerId);
        return {
          customers: [
            { id: "tulips", name: "Annas Tulips" },
            { id: "cafe", name: "Carls Cafe", resellerId: "agency" },
          ],
        };
      },
    });
    service(HostingService, { listAccounts: () => ({}) });
    service(HelpService, {
      readMyTicket: () => ({
        ticket: { id: "t2", number: "T-2", subject: "Slow", state: TicketState.OPEN },
        passedFrom: { id: "t1", number: "T-1" },
      }),
    });
  });
  return {
    asked,
    view: renderWithApi(
      <StepUpProvider>
        <Known>{ui}</Known>
      </StepUpProvider>,
      transport,
    ),
  };
}

const ticket = (id: string) => <DeskTicket id="t1" myId={id} onSent={async () => undefined} />;

describe("the desk of a reseller", () => {
  it("lists what their customers ask, and nothing that was set aside", async () => {
    const { asked, view } = show(<Desk myId="x" />);
    expect(await screen.findByRole("link", { name: "It is slow" })).toBeVisible();
    expect(screen.getByText(/^(\d+ (min|days)|\d+ hours?)$/)).toBeVisible();
    expect(asked.lists.every((l) => l.resellerId === "agency")).toBe(true);
    expect(asked.counts.every((c) => c === "agency")).toBe(true);
    expect(screen.queryByRole("button", { name: "With resellers" })).toBeNull();
    expect(screen.queryByRole("link", { name: /Set aside/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Write to a customer" }));
    await screen.findByRole("option", { name: "Carls Cafe" });
    expect(asked.customersOf).toEqual(["agency"]);
    await expectAccessible(view.container);
  });

  it("gives a ticket to one of their own", async () => {
    const { asked } = show(ticket("rosa"));
    fireEvent.click(await screen.findByRole("button", { name: "More about this ticket" }));
    const who = await screen.findByLabelText("Who looks after it");
    expect(
      within(who)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["Nobody", "Max", "Rosa (you)"]);
    fireEvent.change(who, { target: { value: "max" } });
    await waitFor(() => expect(asked.taken[0]).toMatchObject({ id: "t1", userId: "max" }));
  });

  it("passes a ticket on to the host, with what the customer wrote", async () => {
    const { asked, view } = show(ticket("rosa"));
    fireEvent.click(await screen.findByRole("button", { name: "Pass it on…" }));
    const form = screen.getByRole("form", { name: "Ask your host" });
    const text = within(form).getByLabelText("What your host is to know");
    expect(text).toHaveValue("\n\n> It takes long.\n> Since Monday.");
    await expectAccessible(view.container);
    fireEvent.change(text, { target: { value: "Is the server slow?" } });
    fireEvent.click(within(form).getByRole("button", { name: "Ask your host" }));
    await waitFor(() => expect(asked.passed).toHaveLength(1));
    expect(asked.passed[0]).toMatchObject({
      id: "t1",
      topic: TicketTopic.TROUBLE,
      subject: "It is slow",
      text: "Is the server slow?",
    });
    await waitFor(() => expect(screen.queryByRole("form", { name: "Ask your host" })).toBeNull());
  });

  it("shows how it goes with the host", async () => {
    show(ticket("rosa"), {
      more: { passedOn: [{ id: "t2", number: "T-2", state: TicketState.ANSWERED }] },
    });
    const list = await screen.findByRole("list", { name: "Asked of your host" });
    expect(within(list).getByRole("link", { name: "T-2" })).toHaveAttribute(
      "href",
      "/panel/help/t2",
    );
    expect(list).toHaveTextContent("Answered");
  });

  it("leads back from what they asked the host", async () => {
    show(<Question id="t2" />);
    expect(await screen.findByRole("link", { name: "T-1" })).toHaveAttribute(
      "href",
      "/console/support/t1",
    );
  });

  it("has answers of their own", async () => {
    const { asked } = show(<SavedAnswers />);
    fireEvent.click(await screen.findByRole("button", { name: "Write one…" }));
    const form = screen.getByRole("form", { name: "A new answer" });
    expect(form).toHaveTextContent("Only your team reads it.");
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "Restart" } });
    fireEvent.change(within(form).getByLabelText("Text"), { target: { value: "Try again" } });
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(asked.saved[0]).toMatchObject({ resellerId: "agency" }));
    expect(asked.answersOf.every((r) => r === "agency")).toBe(true);
  });
});

describe("what resellers answer, for the staff", () => {
  it("is in a list of its own", async () => {
    const { asked } = show(<Desk myId="x" />, { me: olive });
    fireEvent.click(await screen.findByRole("button", { name: "With resellers" }));
    expect(await screen.findByRole("link", { name: "It is slow" })).toBeVisible();
    expect(screen.getByText("Waits for the reseller")).toBeVisible();
    expect(screen.getByText(/With Rosas Agency/)).toBeVisible();
    // Nobody of the staff answers them, so none can be chosen for that.
    fireEvent.click(screen.getByRole("button", { name: "Several at once" }));
    expect(screen.queryByRole("checkbox", { name: /^Choose/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Several at once" }));
    expect(asked.lists.at(-1)).toMatchObject({ ofResellers: true, resellerId: "" });
    // The reseller writes to their customers.
    fireEvent.click(screen.getByRole("button", { name: "Write to a customer" }));
    await screen.findByRole("option", { name: "Annas Tulips" });
    expect(screen.queryByRole("option", { name: "Carls Cafe" })).toBeNull();
  });

  it("is there to read, and not to answer", async () => {
    show(ticket("olive"), { me: olive });
    expect(await screen.findByText(/Rosas Agency looks after this customer/)).toBeVisible();
    expect(screen.getByText(/It takes long/)).toBeVisible();
    expect(screen.queryByRole("form", { name: "Your answer" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Pass it on…" })).toBeNull();
    expect(screen.queryByLabelText("Who looks after it")).toBeNull();
  });
});
