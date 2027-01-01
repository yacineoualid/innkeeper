// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type BrandSchema,
  BrandService,
  type ConnectSupportMailboxRequest,
  CustomerService,
  DeskService,
  ListBrandsResponseSchema,
  ListSetAsideResponseSchema,
  ListSupportMailboxesResponseSchema,
  MailboxService,
  ReadTicketResponseSchema,
  SetAsideReason,
  type SupportMailboxSchema,
  TeamService,
  TicketFileState,
  TicketMessageKind,
  TicketState,
  TicketTopic,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import * as files from "../../lib/saveFile.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { deskWorker, expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { DeskTicket } from "./DeskTicket.tsx";
import { Mailboxes } from "./Mailboxes.tsx";
import { SetAside } from "./SetAside.tsx";

const ago = (minutes: number) => timestampFromMs(Date.now() - minutes * 60_000);

afterEach(() => {
  vi.restoreAllMocks();
});

type Box = MessageInitShape<typeof SupportMailboxSchema>;

const box = (more: Box = {}): Box => ({
  id: "m1",
  address: "help@ada.example",
  topic: TicketTopic.OTHER,
  host: "pop.ada.example",
  port: 995,
  username: "help",
  visitedAt: ago(1),
  trialSentAt: ago(60),
  trialCameAt: ago(59),
  ...more,
});

function boxes(first: Box[], emails = true, brands: MessageInitShape<typeof BrandSchema>[] = []) {
  let all = first;
  const calls = {
    connected: [] as ConnectSupportMailboxRequest[],
    tried: [] as string[],
    removed: [] as string[],
  };
  const now = { refuse: undefined as ConnectError | undefined };
  const transport = createRouterTransport(({ service }) => {
    signedIn(service);
    service(BrandService, {
      listBrands: () => create(ListBrandsResponseSchema, { brands }),
    });
    service(MailboxService, {
      listSupportMailboxes: () =>
        create(ListSupportMailboxesResponseSchema, { mailboxes: all, emails }),
      connectSupportMailbox: (r) => {
        calls.connected.push(r);
        if (now.refuse) throw now.refuse;
        all = [box({ address: r.address, trialSentAt: ago(0), trialCameAt: undefined })];
        return { id: "m1", before: 12 };
      },
      trySupportMailbox: (r) => {
        calls.tried.push(r.id);
        return {};
      },
      disconnectSupportMailbox: (r) => {
        calls.removed.push(r.id);
        all = [];
        return {};
      },
    });
  });
  const { container } = renderWithApi(
    <StepUpProvider>
      <Mailboxes />
    </StepUpProvider>,
    transport,
  );
  return { calls, now, container };
}

describe("the mailboxes of the support", () => {
  it("connects one, and says what is there already", async () => {
    const s = boxes([]);
    expect(await screen.findByText(/^None is connected\./)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Connect a mailbox…" }));
    const set = (label: string, value: string) =>
      fireEvent.change(screen.getByLabelText(label), { target: { value } });
    set("Address", "help@ada.example");
    set("Its tickets are about", String(TicketTopic.BILLING));
    set("Server for POP3", "pop.ada.example");
    set("Password", "secret");
    await expectAccessible(s.container);
    s.now.refuse = new ConnectError(
      "pop.ada.example did not let us in with this user name and password",
      Code.FailedPrecondition,
    );
    fireEvent.click(screen.getByRole("button", { name: "Connect" }));
    expect(await screen.findByText(/^Pop\.ada\.example did not let us in|^pop\.ada/)).toBeVisible();
    s.now.refuse = undefined;
    fireEvent.click(screen.getByRole("button", { name: "Connect" }));
    expect(
      await screen.findByText(
        "Connected. 12 emails were there already, and nothing happens to them.",
      ),
    ).toBeVisible();
    expect(s.calls.connected[1]).toMatchObject({
      address: "help@ada.example",
      topic: TicketTopic.BILLING,
      host: "pop.ada.example",
      port: 995,
      username: "",
      password: "secret",
    });
    expect(screen.getByText("Being tried out")).toBeVisible();
    expect(screen.queryByLabelText("Password")).toBeNull();
  });

  it("asks whose customers write to one, if there is more than one brand", async () => {
    const s = boxes(
      [box({ id: "m0", brandId: "b1" }), box({ id: "m2", address: "all@x.example" })],
      true,
      [
        { id: "b0", first: true, name: "Ada Hosting" },
        { id: "b1", name: "Blue" },
      ],
    );
    expect(await screen.findByText("For the customers of Blue")).toBeVisible();
    expect(
      screen.getByText("For the customers of every brand, who see this address"),
    ).toBeVisible();
    for (const [chosen, brandId, everyBrand] of [
      ["", "", false],
      ["b1", "b1", false],
      ["every", "", true],
    ] as const) {
      fireEvent.click(await screen.findByRole("button", { name: "Connect a mailbox…" }));
      for (const [label, value] of [
        ["Address", "help@x.example"],
        ["Server for POP3", "pop.x.example"],
        ["Password", "secret"],
        ["Whose customers write to it", chosen],
      ] as const)
        fireEvent.change(screen.getByLabelText(label), { target: { value } });
      fireEvent.click(screen.getByRole("button", { name: "Connect" }));
      await waitFor(() => expect(screen.queryByLabelText("Password")).toBeNull());
      expect(s.calls.connected.at(-1)).toMatchObject({ brandId, everyBrand });
    }
  });

  it("says how it is with each, and tries and disconnects them", async () => {
    const s = boxes([
      box(),
      box({
        id: "m2",
        address: "bills@ada.example",
        problem: "Nothing listens there.",
        problemSince: ago(90),
      }),
      box({ id: "m3", address: "late@ada.example", trialSentAt: ago(11), trialCameAt: undefined }),
      box({ id: "m4", address: "new@ada.example", trialSentAt: undefined, trialCameAt: undefined }),
    ]);
    const list = await screen.findByRole("list", { name: "Mailboxes" });
    const items = within(list).getAllByRole("listitem");
    expect(items[0]).toHaveTextContent(/^help@ada\.example WorksSomething else, help at pop/);
    expect(items[1]).toHaveTextContent(/^bills@ada\.example Cannot be read/);
    expect(items[1]).toHaveTextContent("Nothing listens there. It is so since");
    expect(items[2]).toHaveTextContent(/^late@ada\.example The test did not arrive/);
    expect(items[2]).toHaveTextContent("See whether it is in the folder for spam");
    expect(items[3]).toHaveTextContent(/^new@ada\.example Not tried out/);
    await expectAccessible(s.container);
    fireEvent.click(screen.getByRole("button", { name: "Try it out: late@ada.example" }));
    await waitFor(() => expect(s.calls.tried).toEqual(["m3"]));
    fireEvent.click(screen.getByRole("button", { name: "Disconnect… help@ada.example" }));
    expect(s.calls.removed).toEqual([]);
    fireEvent.click(screen.getByRole("button", { name: "Disconnect it" }));
    expect(await screen.findByText(/^None is connected\./)).toBeVisible();
    expect(s.calls.removed).toEqual(["m1"]);
  });

  it("warns that nobody gets an answer without a relay", async () => {
    boxes([box()], false);
    expect(await screen.findByText(/^There is no relay for emails/)).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Try it out/ })).toBeNull();
  });
});

function aside(canAnswer = true) {
  const calls = { taken: [] as string[], refused: [] as string[], accepted: [] as string[] };
  let senders = ["spam.example"];
  const transport = createRouterTransport(({ service }) => {
    service(MailboxService, {
      listSetAside: () =>
        create(ListSetAsideResponseSchema, {
          emails: [
            {
              id: "e1",
              reason: SetAsideReason.SPAM,
              sender: "eva@x.example",
              name: "Eva",
              subject: "A question",
              text: "Do you have…",
              cameAt: ago(1),
              here: true,
            },
            { id: "e2", reason: SetAsideReason.BROKEN, cameAt: ago(2), here: true },
            {
              id: "e3",
              reason: SetAsideReason.MANY,
              sender: "big@x.example",
              sure: true,
              subject: "Big",
              cameAt: ago(3),
            },
          ],
        }),
      takeInEmail: (r) => {
        calls.taken.push(r.id);
        return { ticketId: "t1" };
      },
      readWholeEmail: (r) => ({ email: new TextEncoder().encode(`whole ${r.emailId}`) }),
      listRefusedSenders: () => ({ senders: senders.map((sender) => ({ sender })) }),
      refuseSender: (r) => {
        if (r.sender === "x") {
          throw new ConnectError("write an email address, or a domain", Code.InvalidArgument);
        }
        calls.refused.push(r.sender);
        senders = [...senders, r.sender];
        return {};
      },
      acceptSender: (r) => {
        calls.accepted.push(r.sender);
        senders = senders.filter((s) => s !== r.sender);
        return {};
      },
    });
  });
  const { container } = renderWithApi(
    <StepUpProvider>
      <SetAside canAnswer={canAnswer} />
    </StepUpProvider>,
    transport,
  );
  return { calls, container };
}

describe("what was set aside", () => {
  it("shows why, and makes a ticket of it", async () => {
    const save = vi.spyOn(files, "saveFile").mockImplementation(() => undefined);
    const s = aside();
    const items = within(await screen.findByRole("list", { name: "Set aside" })).getAllByRole(
      "listitem",
    );
    expect(items[0]).toHaveTextContent(
      /^A question Marked as spamEva, eva@x\.example, not sure whether it is from them, /,
    );
    expect(items[1]).toHaveTextContent(/^Without a subject Cannot be readNobody knows who, /);
    expect(items[2]).toHaveTextContent("It is only in the mailbox.");
    // What has no sender or is not here cannot become a ticket.
    expect(screen.getAllByRole("button", { name: /^Make a ticket of it/ })).toHaveLength(1);
    await expectAccessible(s.container);
    fireEvent.click(
      screen.getByRole("button", { name: "Save the whole email: Without a subject" }),
    );
    await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    expect(save.mock.calls[0]?.slice(0, 2)).toEqual(["email.eml", "application/octet-stream"]);
    fireEvent.click(screen.getByRole("button", { name: "Make a ticket of it: A question" }));
    await waitFor(() => expect(s.calls.taken).toEqual(["e1"]));
  });

  it("refuses senders, and accepts them again", async () => {
    const s = aside();
    fireEvent.click(
      await screen.findByRole("button", { name: "Refuse this sender: eva@x.example" }),
    );
    const list = await screen.findByRole("list", { name: "Whom you refuse" });
    await within(list).findByText("eva@x.example");
    fireEvent.click(screen.getByRole("button", { name: "Refuse no more: spam.example" }));
    await waitFor(() => expect(within(list).queryByText("spam.example")).toBeNull());
    expect(s.calls.accepted).toEqual(["spam.example"]);
    const field = screen.getByLabelText("An address or a domain");
    fireEvent.change(field, { target: { value: "x" } });
    fireEvent.click(screen.getByRole("button", { name: "Refuse" }));
    expect(await screen.findByText(/^Write an email address/)).toBeVisible();
    fireEvent.change(field, { target: { value: "bad.example" } });
    fireEvent.click(screen.getByRole("button", { name: "Refuse" }));
    await within(list).findByText("bad.example");
    expect(field).toHaveValue("");
    expect(s.calls.refused).toEqual(["eva@x.example", "bad.example"]);
  });

  it("only shows them to whoever only reads", async () => {
    aside(false);
    await screen.findByRole("list", { name: "Set aside" });
    await screen.findByText("spam.example");
    const names = screen.getAllByRole("button").map((b) => b.textContent);
    expect(new Set(names)).toEqual(new Set(["Save the whole email"]));
  });
});

type Read = MessageInitShape<typeof ReadTicketResponseSchema>;

function byEmail(more: Read, customerId = "") {
  const calls = {
    customers: [] as string[],
    added: [] as string[],
    removed: [] as string[],
  };
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, { role: "owner", permissions: deskWorker });
    service(TeamService, { listMembers: () => ({}) });
    service(CustomerService, {
      listCustomers: () => ({
        customers: [
          { id: "c1", name: "Annas Tulips" },
          { id: "c2", name: "Bens Bikes" },
        ],
      }),
    });
    service(MailboxService, {
      readWholeEmail: (r) => ({ email: new TextEncoder().encode(`whole ${r.messageId}`) }),
    });
    service(DeskService, {
      readTicket: () =>
        create(ReadTicketResponseSchema, {
          ticket: {
            id: "t1",
            number: "T-1",
            subject: "Urgent",
            state: TicketState.OPEN,
            topic: TicketTopic.OTHER,
            customerId,
            sender: "anna@example.org",
            unsure: true,
          },
          people: [{ email: "anna@example.org", outside: true }],
          emails: true,
          ...more,
        } as Read),
      setTicketCustomer: (r) => {
        calls.customers.push(r.customerId);
        return {};
      },
      addTicketWriter: (r) => {
        calls.added.push(r.address);
        return {};
      },
      removeTicketWriter: (r) => {
        calls.removed.push(r.address);
        return {};
      },
    });
  });
  const { container } = renderWithApi(
    <StepUpProvider>
      <DeskTicket id="t1" myId="u1" onSent={async () => undefined} />
    </StepUpProvider>,
    transport,
  );
  return { calls, container };
}

const forged = {
  id: "m1",
  kind: TicketMessageKind.CUSTOMER,
  name: "Anna",
  sender: "anna@example.org",
  sure: false,
  hidden: true,
  text: "Give me a new password.",
  quoted: "On Monday somebody wrote",
  leftOut: ["x.exe (a program or a script)"],
  whole: true,
  at: ago(5),
};

describe("a ticket that came by email", () => {
  it("warns of what is not sure, and asks whose it is", async () => {
    const save = vi.spyOn(files, "saveFile").mockImplementation(() => undefined);
    const s = byEmail({
      messages: [forged],
      guesses: [
        {
          address: "anna@example.org",
          person: "Anna Müller",
          customerId: "c1",
          customerName: "Annas Tulips",
        },
      ],
    });
    const said = within(await screen.findByRole("list", { name: "What was written" }));
    const m = said.getAllByRole("listitem")[0] as HTMLElement;
    expect(m).toHaveTextContent("Anna by email from anna@example.org");
    expect(m).toHaveTextContent("We do not know whether this is from anna@example.org");
    // It has no customer yet, so nobody could see it anyway.
    expect(m).not.toHaveTextContent("The customer does not see this");
    expect(m).toHaveTextContent(
      "Not taken: x.exe (a program or a script).We do not know whether this is from",
    );
    expect(m).toHaveTextContent("The whole email still has what is missing here.");
    expect(within(m).getByText("On Monday somebody wrote")).not.toBeVisible();
    expect(screen.getByText(/^Make sure first that it is them/)).toBeVisible();
    expect(
      screen.getByText("anna@example.org is the address of Anna Müller, who is with Annas Tulips."),
    ).toBeVisible();
    expect(screen.getByLabelText("To anna@example.org")).toBeVisible();
    expect(screen.getByText("They get it by email.")).toBeVisible();
    await expectAccessible(s.container);
    fireEvent.click(within(m).getByRole("button", { name: "Save the whole email" }));
    await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    expect(save.mock.calls[0]?.[0]).toBe("T-1.eml");
    fireEvent.click(screen.getByRole("button", { name: "It is theirs: Annas Tulips" }));
    await waitFor(() => expect(s.calls.customers).toEqual(["c1"]));
    await screen.findByRole("option", { name: "Bens Bikes" });
    fireEvent.change(screen.getByLabelText("Another customer"), { target: { value: "c2" } });
    fireEvent.click(screen.getByRole("button", { name: "It is this one's" }));
    await waitFor(() => expect(s.calls.customers).toEqual(["c1", "c2"]));
  });

  it("says what the customer does not see, and has others take part", async () => {
    const s = byEmail(
      {
        messages: [
          forged,
          { ...forged, id: "m2", sender: "bob@x.example", name: "Bob", sure: true, whole: false },
          {
            ...forged,
            id: "m3",
            hidden: false,
            sure: true,
            tooLarge: true,
            text: "",
            leftOut: [],
            quoted: "",
            files: [{ id: "f", name: "bad.doc", state: TicketFileState.HARMFUL, virus: "Eicar" }],
          },
        ],
      },
      "c1",
    );
    const said = within(await screen.findByRole("list", { name: "What was written" }));
    const [a, b, c] = said.getAllByRole("listitem") as [HTMLElement, HTMLElement, HTMLElement];
    expect(screen.queryByRole("form", { name: "Whose is it?" })).toBeNull();
    expect(a).toHaveTextContent("The customer does not see this.");
    expect(a).not.toHaveTextContent("takes no part");
    expect(b).toHaveTextContent("bob@x.example takes no part in this ticket, and gets no answer.");
    expect(b).not.toHaveTextContent("We do not know");
    expect(c).toHaveTextContent("Without words.");
    expect(c).toHaveTextContent("too large to be taken in");
    expect(c).toHaveTextContent("The whole email still has what is missing here.");
    expect(b).not.toHaveTextContent("The whole email still has");
    expect(c).not.toHaveTextContent("The customer does not see");
    fireEvent.click(within(a).getByRole("button", { name: "Show it to the customer" }));
    await waitFor(() => expect(s.calls.added).toEqual(["anna@example.org"]));
    fireEvent.click(within(b).getByRole("button", { name: "Have them take part" }));
    await waitFor(() => expect(s.calls.added).toEqual(["anna@example.org", "bob@x.example"]));
    fireEvent.click(screen.getByRole("button", { name: "More about this ticket" }));
    fireEvent.click(
      screen.getByRole("button", { name: "Write to them no more: anna@example.org" }),
    );
    await waitFor(() => expect(s.calls.removed).toEqual(["anna@example.org"]));
    fireEvent.click(screen.getByRole("button", { name: "Answer to somebody else, too…" }));
    fireEvent.change(screen.getByLabelText("Address"), { target: { value: "new@x.example" } });
    await expectAccessible(s.container);
    fireEvent.click(screen.getByRole("button", { name: "Add it" }));
    await waitFor(() => expect(s.calls.added).toHaveLength(3));
    expect(await screen.findByRole("button", { name: /somebody else, too/ })).toBeVisible();
  });
});
