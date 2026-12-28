// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type AnswerTicketRequest,
  CustomerService,
  DeskService,
  HostingService,
  type ListTicketsRequest,
  ListTicketsResponseSchema,
  ReadTicketResponseSchema,
  type DeskSettings as Settings,
  TeamService,
  TicketMessageKind,
  type TicketMessageSchema,
  type TicketSchema,
  TicketState,
  TicketTopic,
  type WriteTicketRequest,
} from "@innkeeper/api";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { Desk } from "./Desk.tsx";
import { DeskSettings } from "./DeskSettings.tsx";
import { DeskTicket } from "./DeskTicket.tsx";

const day = (n: number) => timestampFromMs(Date.UTC(2027, 0, n, 12));
type Fields = MessageInitShape<typeof TicketSchema>;

const ticket = (id: string, subject: string, more: Fields = {}): Fields => ({
  id,
  number: `T-${id}`,
  subject,
  topic: TicketTopic.TROUBLE,
  state: TicketState.OPEN,
  customerId: "c1",
  customerName: "Annas Tulips",
  askedBy: "Anna",
  since: day(5),
  createdAt: day(4),
  changedAt: day(5),
  ...more,
});

function list(tickets: Fields[]) {
  const calls = { lists: [] as ListTicketsRequest[], wrote: [] as WriteTicketRequest[] };
  const transport = createRouterTransport(({ service }) => {
    service(DeskService, {
      countTickets: () => ({ open: 3, mine: 1 }),
      listTickets: (r) => {
        calls.lists.push(r);
        const all = r.text === "zebra" ? [] : r.page > 0 ? [ticket("9", "The last one")] : tickets;
        return create(ListTicketsResponseSchema, { tickets: all, more: r.page === 0 && !r.text });
      },
      writeTicket: (r) => {
        calls.wrote.push(r);
        throw new ConnectError("nobody would read this", Code.FailedPrecondition);
      },
    });
    service(CustomerService, {
      listCustomers: () => ({
        customers: [
          { id: "c1", name: "Annas Tulips" },
          { id: "c2", name: "Bens Bikes" },
        ],
      }),
    });
    service(HostingService, {
      listAccounts: () => ({
        accounts: [
          { id: "p1", name: "shop", customerId: "c1" },
          { id: "p2", name: "wheels", customerId: "c2" },
        ],
      }),
    });
  });
  return { transport, calls };
}

describe("the list of tickets", () => {
  it("shows whose they are, and what is pressing", async () => {
    const s = list([
      ticket("1", "It is gone", { down: true, about: "shop", takenBy: "Ben" }),
      ticket("2", "A bill", { topic: TicketTopic.BILLING, onTop: true, askedBy: "" }),
      ticket("3", "Odd", { customerId: "", customerName: "", askedBy: "" }),
    ]);
    const { container } = renderWithApi(<Desk canAnswer />, s.transport);
    const items = within(await screen.findByRole("list", { name: "Tickets" })).getAllByRole(
      "listitem",
    );
    expect(items[0]).toHaveTextContent(
      /^It is goneA site is down nowWaits for youAnna of Annas Tulips, Something does not work, shop, waits since Jan 5, 2027.*, Ben looks after it$/,
    );
    expect(items[1]).toHaveTextContent(
      /^A billOn topWaits for youAnnas Tulips, Bills and contracts/,
    );
    expect(items[2]).toHaveTextContent(/Nobody knows who/);
    expect(within(items[0] as HTMLElement).getByRole("link")).toHaveAttribute(
      "href",
      "/console/support/1",
    );
    expect(screen.getByRole("radio", { name: "Waiting (3)" })).toBeChecked();
    await expectAccessible(container);
  });

  it("filters, looks for words, and turns pages", async () => {
    const s = list([ticket("1", "It is gone")]);
    renderWithApi(<Desk canAnswer={false} />, s.transport);
    await screen.findByText("It is gone");
    expect(s.calls.lists[0]).toMatchObject({ state: TicketState.OPEN, mine: false, page: 0 });
    expect(screen.queryByRole("button", { name: "Write to a customer…" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Further in the list" }));
    expect(await screen.findByText("The last one")).toBeVisible();
    expect(screen.getByRole("button", { name: "Further in the list" })).toBeDisabled();
    // Another choice begins at the first page again.
    fireEvent.click(screen.getByRole("radio", { name: "Yours" }));
    expect(await screen.findByText("It is gone")).toBeVisible();
    expect(s.calls.lists.at(-1)).toMatchObject({ state: 0, mine: true, page: 0 });
    fireEvent.change(screen.getByLabelText("About"), { target: { value: TicketTopic.BILLING } });
    await waitFor(() => expect(s.calls.lists.at(-1)?.topic).toBe(TicketTopic.BILLING));
    fireEvent.change(screen.getByRole("searchbox"), { target: { value: "zebra" } });
    fireEvent.click(screen.getByRole("button", { name: "Find" }));
    expect(await screen.findByText("Nothing fits")).toBeVisible();
    fireEvent.change(screen.getByRole("searchbox"), { target: { value: "" } });
    expect(await screen.findByText("It is gone")).toBeVisible();
  });

  it("begins one for a customer", async () => {
    const s = list([]);
    const { container } = renderWithApi(<Desk canAnswer />, s.transport);
    expect(await screen.findByText("Nobody waits for you")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Write to a customer…" }));
    const form = within(screen.getByRole("form", { name: "Write to a customer" }));
    fireEvent.change(form.getByLabelText("Subject"), { target: { value: "Your call" } });
    fireEvent.change(form.getByLabelText("Text"), { target: { value: "As we said." } });
    fireEvent.click(form.getByRole("button", { name: "Send it" }));
    expect(await screen.findByText("Choose a customer.")).toBeVisible();
    await form.findByRole("option", { name: "Bens Bikes" });
    fireEvent.change(form.getByLabelText("Customer"), { target: { value: "c2" } });
    // Only theirs.
    await form.findByRole("option", { name: "wheels" });
    expect(form.queryByRole("option", { name: "shop" })).toBeNull();
    fireEvent.change(form.getByLabelText("Project"), { target: { value: "p2" } });
    await expectAccessible(container);
    fireEvent.click(form.getByRole("button", { name: "Send it" }));
    expect(await screen.findByText("Nobody would read this.")).toBeVisible();
    expect(s.calls.wrote[0]).toMatchObject({
      customerId: "c2",
      projectId: "p2",
      topic: TicketTopic.TROUBLE,
      subject: "Your call",
      text: "As we said.",
    });
  });
});

type Read = MessageInitShape<typeof ReadTicketResponseSchema>;

function one(more: Read = {}, first: Fields = {}) {
  const now = {
    ticket: ticket("t1", "It is gone", { projectId: "p1", about: "shop", ...first }),
    messages: [
      {
        id: "m1",
        kind: TicketMessageKind.CUSTOMER,
        name: "Anna",
        text: "See http://evil.example/",
        at: day(4),
      },
      {
        id: "m2",
        kind: TicketMessageKind.NOTE,
        name: "Mia",
        text: "Is it the disk?",
        at: day(5),
      },
    ] as MessageInitShape<typeof TicketMessageSchema>[],
    refuse: undefined as ConnectError | undefined,
  };
  const calls = {
    answers: [] as AnswerTicketRequest[],
    notes: [] as string[],
    drafts: [] as string[],
    taken: [] as string[],
    changed: [] as [TicketTopic, boolean][],
    closed: [] as boolean[],
    deleted: 0,
  };
  const say = (kind: TicketMessageKind, name: string, text: string) => {
    now.messages = [
      ...now.messages,
      { id: `m${now.messages.length + 1}`, kind, name, text, at: day(6), mine: name === "Ben" },
    ];
  };
  const transport = createRouterTransport(({ service }) => {
    signedIn(service);
    service(TeamService, {
      listMembers: () => ({
        members: [
          { user: { id: "u1", name: "Ben" }, role: "support" },
          { user: { id: "u2", name: "Mia" }, role: "owner" },
          { user: { id: "u3", name: "Aud" }, role: "auditor" },
        ],
      }),
    });
    service(DeskService, {
      readTicket: () =>
        create(ReadTicketResponseSchema, {
          ticket: now.ticket,
          messages: now.messages,
          people: [{ name: "Anna", email: "anna@example.org" }],
          emails: true,
          ...more,
        } as Read),
      answerTicket: (r) => {
        calls.answers.push(r);
        if (now.refuse) throw now.refuse;
        say(TicketMessageKind.STAFF, "Ben", r.text);
        now.ticket = {
          ...now.ticket,
          state: r.close ? TicketState.CLOSED : TicketState.ANSWERED,
        };
        return {};
      },
      noteTicket: (r) => {
        calls.notes.push(r.text);
        say(TicketMessageKind.NOTE, "Ben", r.text);
        return {};
      },
      keepAnswer: (r) => {
        calls.drafts.push(r.text);
        return {};
      },
      takeTicket: (r) => {
        calls.taken.push(r.userId);
        now.ticket = { ...now.ticket, takenById: r.userId, takenBy: r.userId ? "x" : "" };
        return {};
      },
      changeTicket: (r) => {
        calls.changed.push([r.topic, r.onTop]);
        now.ticket = { ...now.ticket, topic: r.topic, onTop: r.onTop };
        return {};
      },
      closeTicket: (r) => {
        calls.closed.push(r.closed);
        now.ticket = {
          ...now.ticket,
          state: r.closed ? TicketState.CLOSED : TicketState.OPEN,
        };
        return {};
      },
      deleteTicket: () => {
        calls.deleted++;
        return {};
      },
    });
  });
  const show = (canAnswer = true) =>
    renderWithApi(
      <StepUpProvider>
        <DeskTicket id="t1" canAnswer={canAnswer} canLook={false} canBill={false} myId="u1" />
      </StepUpProvider>,
      transport,
    );
  return { calls, now, say, show };
}

afterEach(() => {
  vi.useRealTimers();
});

describe("a ticket, for the staff", () => {
  it("shows what was written, and answers", async () => {
    const s = one({
      follows: { id: "t0", number: "T-0" },
      followedBy: [{ id: "t2", number: "T-2" }],
      drafts: [{ name: "Mia", at: day(6) }],
      helped: false,
      helpedWhy: "It took a day.",
    });
    const { container } = s.show();
    const said = within(await screen.findByRole("list", { name: "What was written" }));
    expect(said.getAllByRole("listitem")[0]).toHaveTextContent(/^AnnaJan 4, 2027/);
    expect(said.getAllByRole("listitem")[1]).toHaveTextContent(/^Mianoted for the staff/);
    // What a stranger writes cannot be clicked.
    expect(said.queryByRole("link")).toBeNull();
    expect(screen.getByRole("link", { name: "Anna of Annas Tulips" })).toHaveAttribute(
      "href",
      "/console/customers/c1",
    );
    expect(screen.getByRole("link", { name: "The project shop" })).toHaveAttribute(
      "href",
      "/panel/projects/p1",
    );
    expect(screen.getByRole("link", { name: "T-0" })).toHaveAttribute(
      "href",
      "/console/support/t0",
    );
    expect(screen.getByRole("link", { name: "T-2" })).toHaveAttribute(
      "href",
      "/console/support/t2",
    );
    expect(screen.getByText(/^Mia has begun an answer, on Jan 6, 2027/)).toBeVisible();
    expect(screen.getByText("It has not helped them. They write: “It took a day.”")).toBeVisible();
    await expectAccessible(container);

    const send = screen.getByRole("button", { name: "Send" });
    expect(send).toBeDisabled();
    fireEvent.change(screen.getByLabelText("To Anna"), { target: { value: "It is back." } });
    fireEvent.click(send);
    expect(await screen.findByText("Waits for the customer")).toBeVisible();
    expect(s.calls.answers[0]).toMatchObject({ text: "It is back.", seenId: "m2", close: false });
    expect(screen.getByLabelText("To Anna")).toHaveValue("");
    fireEvent.change(screen.getByLabelText("To Anna"), { target: { value: "Done." } });
    fireEvent.click(screen.getByRole("button", { name: "Send, and close it" }));
    expect(await screen.findByText("Closed")).toBeVisible();
    expect(s.calls.answers[1]).toMatchObject({ seenId: "m3", close: true });
  });

  it("stops whoever writes past somebody else", async () => {
    const s = one();
    s.show();
    const box = await screen.findByLabelText("To Anna");
    fireEvent.change(box, { target: { value: "Have you tried" } });
    s.say(TicketMessageKind.CUSTOMER, "Anna", "It works again!");
    s.now.refuse = new ConnectError("Anna has written something meanwhile", Code.Aborted);
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByText("Anna has written something meanwhile.")).toBeVisible();
    // It is on the page now, and what they wrote is there still.
    expect(await screen.findByText("It works again!")).toBeVisible();
    expect(screen.getByText("Anna has written something since you began.")).toBeVisible();
    expect(box).toHaveValue("Have you tried");
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
    s.now.refuse = undefined;
    fireEvent.click(screen.getByRole("button", { name: "I have read it" }));
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(s.calls.answers).toHaveLength(2));
    expect(s.calls.answers[1]?.seenId).toBe("m3");
  });

  it("keeps what one has begun, and has it there again", async () => {
    const s = one({ draft: "Have you" });
    s.show();
    const box = await screen.findByLabelText("To Anna");
    expect(box).toHaveValue("Have you");
    vi.useFakeTimers();
    fireEvent.change(box, { target: { value: "Have you t" } });
    fireEvent.change(box, { target: { value: "Have you tried" } });
    await act(() => vi.advanceTimersByTimeAsync(1400));
    expect(s.calls.drafts).toEqual([]);
    await act(() => vi.advanceTimersByTimeAsync(200));
    expect(s.calls.drafts).toEqual(["Have you tried"]);
    fireEvent.change(box, { target: { value: "" } });
    await act(() => vi.advanceTimersByTimeAsync(1600));
    expect(s.calls.drafts).toEqual(["Have you tried", ""]);
  });

  it("keeps notes apart from answers", async () => {
    const s = one();
    const { container } = s.show();
    const box = await screen.findByLabelText("To Anna");
    fireEvent.change(box, { target: { value: "It is back." } });
    fireEvent.click(screen.getByRole("button", { name: "Write a note…" }));
    // While one writes a note, there is nothing that would send it.
    expect(screen.queryByRole("button", { name: /^Send/ })).toBeNull();
    await expectAccessible(container);
    fireEvent.change(screen.getByLabelText("Only the staff read this"), {
      target: { value: "Yes, it is." },
    });
    fireEvent.click(screen.getByRole("button", { name: "Keep the note" }));
    expect(await screen.findByText("Yes, it is.")).toBeVisible();
    expect(s.calls.notes).toEqual(["Yes, it is."]);
    expect(s.calls.answers).toEqual([]);
    // What they had begun is there still, and their own note is nothing that they have not read.
    expect(await screen.findByLabelText("To Anna")).toHaveValue("It is back.");
    expect(screen.queryByText(/since you began/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(s.calls.answers).toHaveLength(1));
    expect(s.calls.answers[0]?.seenId).toBe("m3");
  });

  it("says who gets no email", async () => {
    one({
      emails: false,
      people: [{ name: "Anna", email: "anna@example.org", problem: "They are gone." }],
    }).show();
    expect(await screen.findByText("Anna, anna@example.org: They are gone.")).toBeVisible();
    expect(screen.getByText(/There is no relay for emails/)).toBeVisible();
  });

  it("gives it to somebody, changes what it is about, and deletes it", async () => {
    const s = one();
    s.show();
    const who = await screen.findByLabelText("Who looks after it");
    await within(who).findByRole("option", { name: "Ben (you)" });
    expect(within(who).queryByRole("option", { name: "Aud" })).toBeNull();
    fireEvent.change(who, { target: { value: "u2" } });
    await waitFor(() => expect(who).toHaveValue("u2"));
    fireEvent.click(screen.getByRole("button", { name: "Take it" }));
    await waitFor(() => expect(who).toHaveValue("u1"));
    expect(s.calls.taken).toEqual(["u2", "u1"]);
    expect(screen.queryByRole("button", { name: "Take it" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Put it on top" }));
    expect(await screen.findByText("On top")).toBeVisible();
    fireEvent.change(screen.getByLabelText("About"), { target: { value: TicketTopic.OTHER } });
    await waitFor(() =>
      expect(s.calls.changed).toEqual([
        [TicketTopic.TROUBLE, true],
        [TicketTopic.OTHER, true],
      ]),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Close it without a word" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open it again" }));
    await waitFor(() => expect(s.calls.closed).toEqual([true, false]));
    fireEvent.click(screen.getByRole("button", { name: "Delete it…" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete the ticket" }));
    await waitFor(() => expect(s.calls.deleted).toBe(1));
  });

  it("has no buttons for those who only read", async () => {
    one().show(false);
    await screen.findByRole("list", { name: "What was written" });
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.queryByRole("textbox")).toBeNull();
  });
});

describe("the settings of the support", () => {
  it("saves them", async () => {
    const saved: (Settings | undefined)[] = [];
    let refuse = true;
    const transport = createRouterTransport(({ service }) => {
      service(DeskService, {
        readDeskSettings: () => ({ settings: { offered: true, keepYears: 2 } }),
        saveDeskSettings: (r) => {
          if (refuse)
            throw new ConnectError("keep them for ten years at most", Code.InvalidArgument);
          saved.push(r.settings);
          return {};
        },
      });
    });
    const { container } = renderWithApi(<DeskSettings />, transport);
    fireEvent.click(await screen.findByLabelText("Customers can ask for help in their panel"));
    fireEvent.change(screen.getByLabelText("Delete closed tickets after"), {
      target: { value: "5" },
    });
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Keep them for ten years at most.")).toBeVisible();
    refuse = false;
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Saved.")).toBeVisible();
    expect(saved[0]).toMatchObject({ offered: false, keepYears: 5 });
  });
});
