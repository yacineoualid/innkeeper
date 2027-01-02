// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type AnswerTogetherRequest,
  AnswerTogetherResponseSchema,
  type BeginLookRequest,
  BesideService,
  CustomerService,
  DeskService,
  ListTicketsResponseSchema,
  ReadBesideJobsResponseSchema,
  ReadBesideResponseSchema,
  ReadTicketResponseSchema,
  type SavedAnswer,
  SavedAnswerSchema,
  TeamService,
  TicketMessageKind,
  type TicketSchema,
  TicketState,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { deskWorker, expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { Desk } from "./Desk.tsx";
import { DeskTicket } from "./DeskTicket.tsx";
import { SavedAnswers } from "./Saved.tsx";

const at = (n: number) => timestampFromMs(Date.UTC(2027, 0, n, 12));
type Fields = MessageInitShape<typeof TicketSchema>;
type Known = MessageInitShape<typeof ReadBesideResponseSchema>;
type Jobs = MessageInitShape<typeof ReadBesideJobsResponseSchema>;

const ticket = (id: string, subject: string, more: Fields = {}): Fields => ({
  id,
  number: `T-${id}`,
  subject,
  state: TicketState.OPEN,
  customerId: "c1",
  customerName: "Annas Tulips",
  askedBy: "Anna",
  lastMessageId: `last of ${id}`,
  since: at(5),
  createdAt: at(4),
  ...more,
});

const all: Known = {
  customerSince: at(1),
  others: [
    ticket("2", "The one before", { state: TicketState.ANSWERED }),
    ...["3", "4", "5", "6", "7"].map((n) => ticket(n, `Older ${n}`)),
  ],
  projects: [
    { id: "p1", name: "shop", plan: "Small" },
    { id: "p2", name: "blog", suspendedAt: at(3), suspendedFor: "It sent spam" },
  ],
  moreProjects: 4,
  troubles: [
    { projectId: "p1", project: "shop", text: "tulips.example is down.", beganAt: at(5) },
    {
      projectId: "p2",
      project: "blog",
      text: "The backup failed.",
      beganAt: at(4),
      endedAt: at(4),
    },
  ],
  domains: [
    { id: "d1", name: "tulips.example", expiresAt: at(9) },
    { id: "d2", name: "new.example" },
  ],
  lateBills: [
    {
      id: "b1",
      number: "R-7",
      dueOn: at(2),
      owed: { units: 1190n, currency: "EUR", decimals: 2 },
    },
  ],
};

const someJobs: Jobs = {
  troubles: [
    {
      projectId: "p1",
      project: "shop",
      text: "The job “cleanup” failed.",
      beganAt: at(4),
      endedAt: at(4),
    },
  ],
  unknown: ["wiki"],
};

function server(
  known: Known = all,
  t: Fields = ticket("1", "It is gone", { projectId: "p1" }),
  jobs: Jobs = someJobs,
  permissions = deskWorker,
) {
  const saved: SavedAnswer[] = [
    create(SavedAnswerSchema, { id: "a1", name: "Hello", language: "en", text: "Hello Anna" }),
    create(SavedAnswerSchema, { id: "a2", name: "Hallo", language: "de", text: "Zu {project}" }),
  ];
  const calls = {
    asked: [] as string[],
    joined: [] as [string, string][],
    together: [] as AnswerTogetherRequest[],
    saved: [] as SavedAnswer[],
    deleted: [] as string[],
    looks: [] as BeginLookRequest[],
    drafts: [] as string[],
  };
  const now = { leftOut: [] as string[], jobs, refuse: undefined as ConnectError | undefined };
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, { role: "owner", permissions });
    service(TeamService, { listMembers: () => ({}) });
    service(DeskService, {
      countTickets: () => ({ open: 2 }),
      listTickets: () =>
        create(ListTicketsResponseSchema, {
          tickets: [ticket("1", "It is gone"), ticket("8", "Gone, too")],
        }),
      readTicket: () =>
        create(ReadTicketResponseSchema, {
          ticket: t,
          messages: [
            { id: "m1", kind: TicketMessageKind.CUSTOMER, name: "Anna", text: "Help", at: at(4) },
          ],
          people: [{ name: "Anna", email: "anna@example.org" }],
          emails: true,
        }),
      keepAnswer: (r) => {
        calls.drafts.push(r.text);
        return {};
      },
    });
    service(BesideService, {
      readBeside: (r) => {
        calls.asked.push(r.ticketId);
        return create(ReadBesideResponseSchema, known);
      },
      readBesideJobs: () => create(ReadBesideJobsResponseSchema, now.jobs),
      listSavedAnswers: (r) => {
        calls.asked.push(`answers for ${r.ticketId || "all"}`);
        return { answers: saved };
      },
      saveSavedAnswer: (r) => {
        if (now.refuse) throw now.refuse;
        if (r.answer) calls.saved.push(r.answer);
        return { id: "a1" };
      },
      deleteSavedAnswer: (r) => {
        calls.deleted.push(r.id);
        saved.splice(0, saved.length);
        return {};
      },
      joinTickets: (r) => {
        if (now.refuse) throw now.refuse;
        calls.joined.push([r.fromId, r.intoId]);
        return {};
      },
      answerTogether: (r) => {
        calls.together.push(r);
        return create(AnswerTogetherResponseSchema, {
          answered: r.tickets.length - now.leftOut.length,
          leftOut: now.leftOut,
        });
      },
    });
    service(CustomerService, {
      beginLook: (r) => {
        calls.looks.push(r);
        return { look: { id: "l1" } };
      },
    });
  });
  return { transport, calls, now };
}

const page = (s: ReturnType<typeof server>) =>
  renderWithApi(
    <StepUpProvider>
      <DeskTicket id="1" myId="u1" onSent={async () => undefined} />
    </StepUpProvider>,
    s.transport,
  );

afterEach(() => {
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
});

describe("what stands beside a ticket", () => {
  it("says who asks, what they have, and what is wrong there", async () => {
    const s = server();
    const { container } = page(s);
    const side = within(await screen.findByRole("complementary", { name: "Who asks" }));
    expect(await side.findByText(/^Customer since /)).toBeVisible();
    expect(side.getByRole("link", { name: "Annas Tulips" })).toHaveAttribute(
      "href",
      "/console/customers/c1",
    );
    const list = (name: string) =>
      within(side.getByRole("list", { name }))
        .getAllByRole("listitem")
        .map((i) => i.textContent);
    // What is wrong stands above the answer, as that is what one has to know for it.
    const found = screen.getByRole("region", { name: "Innkeeper found this" });
    expect(found).toHaveTextContent(/shop: tulips.example is down\. Since/);
    expect(
      await screen.findByText(
        "The server of wiki does not answer, so nobody knows whether scheduled jobs failed there.",
      ),
    ).toBeVisible();
    const over = within(screen.getByRole("region", { name: "What went wrong in the last day" }));
    expect(over.getAllByRole("listitem").map((i) => i.textContent)).toEqual([
      expect.stringMatching(/^blog: The backup failed\. It ended /),
      expect.stringMatching(/^shop: The job “cleanup” failed\. It ended /),
    ]);
    expect(list("Projects")).toEqual([
      "shopSmall",
      expect.stringMatching(/^blogSuspendedSince January 3: It sent spam$/),
    ]);
    expect(side.getByText("And 4 more")).toBeVisible();
    expect(list("Domains")).toEqual(["tulips.example until January 9, 2027", "new.example"]);
    expect(side.getByRole("link", { name: "tulips.example" })).toHaveAttribute(
      "href",
      "/panel/domains/c1/d1",
    );
    expect(list("Bills that are late")).toEqual(["R-7, €11.90, was to be paid by January 2, 2027"]);
    expect(side.getByRole("link", { name: "R-7" })).toHaveAttribute("href", "/console/bills/c1/b1");
    expect(list("Before this")).toHaveLength(5);
    expect(side.getByRole("link", { name: "The one before" })).toHaveAttribute(
      "href",
      "/console/support/2",
    );
    expect(s.calls.asked).toContain("1");
    await expectAccessible(container);
  });

  it("has no sums and no look for those who may not", async () => {
    page(
      server(
        { ...all, troubles: [], lateBills: [{ id: "b1", number: "R-7", dueOn: at(2) }] },
        undefined,
        {},
        ["support.read"],
      ),
    );
    const side = within(await screen.findByRole("complementary", { name: "Who asks" }));
    expect(
      await screen.findByText("Nothing has failed in their projects in the last day."),
    ).toBeVisible();
    expect(side.getByText("R-7 was to be paid by January 2, 2027")).toBeVisible();
    expect(side.queryByRole("link", { name: "R-7" })).toBeNull();
    expect(side.getByText("new.example")).toBeVisible();
    expect(side.queryByRole("link", { name: "tulips.example" })).toBeNull();
    expect(side.queryByRole("button", { name: "See what they see" })).toBeNull();
  });

  it("has only the address of a stranger who has written nothing else", async () => {
    const s = server(
      {},
      ticket("1", "Who am I", {
        customerId: "",
        customerName: "",
        askedBy: "",
        sender: "x@y.example",
      }),
    );
    page(s);
    await waitFor(() => expect(s.calls.asked).toContain("1"));
    expect(await screen.findByRole("heading", { name: "Whose is it?" })).toBeVisible();
    const side = within(screen.getByRole("complementary", { name: "Who asks" }));
    expect(side.getByText("x@y.example")).toBeVisible();
    expect(side.queryByRole("link")).toBeNull();
    expect(side.queryByRole("button")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "More about this ticket" }));
    expect(screen.queryByRole("button", { name: "Put it into another one…" })).toBeNull();
  });

  it("does not say that nothing failed before it knows", async () => {
    page(server({ ...all, troubles: [] }, undefined, { unknown: ["shop"] }));
    expect(await screen.findByText(/^The server of shop does not answer/)).toBeVisible();
    expect(screen.queryByText(/^Nothing has failed/)).toBeNull();
  });

  it("shows their panel, with the ticket as the reason, and leads back", async () => {
    const assign = vi.fn();
    vi.stubGlobal("location", { ...window.location, assign });
    const s = server();
    page(s);
    fireEvent.change(await screen.findByLabelText("To Anna"), { target: { value: "I look" } });
    fireEvent.click(await screen.findByRole("button", { name: "See what they see" }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/panel/projects/p1"));
    // What was begun is kept before one leaves.
    expect(s.calls.drafts).toEqual(["I look"]);
    expect(s.calls.looks[0]).toMatchObject({ customerId: "c1", reason: "Your ticket T-1" });
    expect(JSON.parse(window.sessionStorage.getItem("innkeeper-look") ?? "")).toEqual({
      id: "l1",
      customerId: "c1",
      back: "/console/support/1",
    });
  });

  it("keeps what was begun when one goes to another page", async () => {
    const s = server();
    const { unmount } = page(s);
    const text = await screen.findByLabelText("To Anna");
    unmount();
    expect(s.calls.drafts).toEqual([]);
    const again = page(s);
    expect(text).not.toBeInTheDocument();
    fireEvent.change(await screen.findByLabelText("To Anna"), { target: { value: "Begun" } });
    again.unmount();
    await waitFor(() => expect(s.calls.drafts).toEqual(["Begun"]));
  });

  it("puts a ticket into another one", async () => {
    const s = server();
    page(s);
    fireEvent.click(await screen.findByRole("button", { name: "More about this ticket" }));
    fireEvent.click(await screen.findByRole("button", { name: "Put it into another one…" }));
    const form = within(screen.getByRole("form", { name: "Put it into another one" }));
    expect(form.getByRole("button", { name: "Join them" })).toBeDisabled();
    // Also those that are not shown beside it.
    expect(form.getAllByRole("option")).toHaveLength(7);
    fireEvent.change(form.getByLabelText("Into"), { target: { value: "2" } });
    s.now.refuse = new ConnectError("they are one already", Code.InvalidArgument);
    fireEvent.click(form.getByRole("button", { name: "Join them" }));
    expect(await form.findByText("They are one already.")).toBeVisible();
    s.now.refuse = undefined;
    fireEvent.click(form.getByRole("button", { name: "Join them" }));
    await waitFor(() => expect(s.calls.joined).toEqual([["1", "2"]]));
  });
});

describe("saved answers", () => {
  it("go into what one writes, and it says what nobody knows", async () => {
    const s = server();
    page(s);
    const put = async (name: RegExp) => {
      fireEvent.click(await screen.findByRole("button", { name: "A saved answer" }));
      const window = within(screen.getByRole("dialog", { name: "Put in a saved answer" }));
      await expectAccessible();
      fireEvent.click(window.getByRole("button", { name }));
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    };
    await put(/^Hello, English/);
    expect(s.calls.asked).toContain("answers for 1");
    const text = screen.getByLabelText<HTMLTextAreaElement>("To Anna");
    expect(text.value).toBe("Hello Anna");
    expect(screen.queryByText(/Nobody knows what to put in/)).toBeNull();
    await put(/^Hallo, German/);
    expect(text.value).toBe("Hello Anna\n\nZu {project}");
    expect(
      screen.getByText("Nobody knows what to put in for {project}. Write it yourself."),
    ).toBeVisible();
  });

  it("are written, changed and deleted", async () => {
    const s = server();
    const { container } = renderWithApi(
      <StepUpProvider>
        <SavedAnswers />
      </StepUpProvider>,
      s.transport,
    );
    expect(await screen.findByText("Hello Anna")).toBeVisible();
    expect(s.calls.asked).toEqual(["answers for all"]);
    fireEvent.click(screen.getByRole("button", { name: "Write one…" }));
    let form = within(screen.getByRole("form", { name: "A new answer" }));
    fireEvent.change(form.getByLabelText("Name"), { target: { value: "Done" } });
    fireEvent.change(form.getByLabelText("Language"), { target: { value: "de" } });
    fireEvent.change(form.getByLabelText("Text"), { target: { value: "Fertig, {name}" } });
    await expectAccessible(container);
    s.now.refuse = new ConnectError("there is one already", Code.AlreadyExists);
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    expect(await form.findByText("There is one already.")).toBeVisible();
    s.now.refuse = undefined;
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("form")).toBeNull());
    expect(s.calls.saved[0]).toMatchObject({
      id: "",
      name: "Done",
      language: "de",
      text: "Fertig, {name}",
    });

    fireEvent.click(screen.getByRole("button", { name: "Change Hallo…" }));
    form = within(screen.getByRole("form", { name: "Change Hallo" }));
    expect(form.getByLabelText("Text")).toHaveValue("Zu {project}");
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(s.calls.saved[1]).toMatchObject({ id: "a2", language: "de" }));
    fireEvent.click(await screen.findByRole("button", { name: "Change Hello…" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete it" }));
    expect(await screen.findByText("There are none yet.")).toBeVisible();
    expect(s.calls.deleted).toEqual(["a1"]);
  });
});

describe("one answer for several", () => {
  const choose = async (s: ReturnType<typeof server>) => {
    const { container } = renderWithApi(
      <StepUpProvider>
        <Desk openId="1" myId="u1" />
      </StepUpProvider>,
      s.transport,
    );
    await screen.findByRole("list", { name: "Tickets" });
    expect(screen.queryByRole("checkbox")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Several at once" }));
    return {
      container,
      form: within(screen.getByRole("form", { name: "Answer several together" })),
    };
  };

  it("goes to those that are chosen, as they were seen", async () => {
    const s = server();
    const { container, form } = await choose(s);
    fireEvent.change(form.getByLabelText("The answer for each"), { target: { value: "Back" } });
    expect(form.getByRole("button", { name: "Send it to 0 tickets" })).toBeDisabled();
    fireEvent.click(screen.getByLabelText("Choose T-1: It is gone"));
    fireEvent.click(screen.getByLabelText("Choose T-8: Gone, too"));
    fireEvent.click(screen.getByLabelText("Choose T-1: It is gone"));
    expect(form.getByRole("button", { name: "Send it to one ticket" })).toBeEnabled();
    fireEvent.click(screen.getByLabelText("Choose T-1: It is gone"));
    expect(form.getByText("For Gone, too, It is gone")).toBeVisible();
    // The words stay as they are: they are put in for each.
    fireEvent.click(await form.findByRole("button", { name: "A saved answer" }));
    fireEvent.click(screen.getByRole("button", { name: /^Hallo, German/ }));
    fireEvent.click(form.getByLabelText("Close them, too"));
    await expectAccessible(container);
    fireEvent.click(form.getByRole("button", { name: "Send it to 2 tickets" }));
    expect(await screen.findByText("2 tickets have your answer.")).toBeVisible();
    expect(s.calls.asked).toContain("answers for all");
    expect(s.calls.together[0]).toMatchObject({
      text: "Back\n\nZu {project}",
      close: true,
      tickets: [
        { ticketId: "8", seenId: "last of 8" },
        { ticketId: "1", seenId: "last of 1" },
      ],
    });
    fireEvent.click(screen.getByRole("button", { name: "Good" }));
    expect(screen.queryByRole("checkbox")).toBeNull();
  });

  it("says who has written meanwhile", async () => {
    const s = server();
    s.now.leftOut = ["T-8"];
    const { form } = await choose(s);
    fireEvent.change(form.getByLabelText("The answer for each"), { target: { value: "Back" } });
    fireEvent.click(screen.getByLabelText("Choose T-1: It is gone"));
    fireEvent.click(screen.getByLabelText("Choose T-8: Gone, too"));
    fireEvent.click(form.getByRole("button", { name: "Send it to 2 tickets" }));
    expect(
      await screen.findByText(
        /^One ticket has your answer. Somebody has written meanwhile in T-8: your answer waits there/,
      ),
    ).toBeVisible();
  });

  it("is not there for those who only read", async () => {
    const s = server(all, undefined, {}, ["support.read"]);
    renderWithApi(<Desk myId="u1" />, s.transport);
    await screen.findByRole("list", { name: "Tickets" });
    expect(screen.queryByRole("button", { name: "Several at once" })).toBeNull();
  });
});
