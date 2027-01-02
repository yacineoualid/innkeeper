// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type AskForHelpRequest,
  BackupService,
  BackupState,
  HelpService,
  HostingService,
  ListMyTicketsResponseSchema,
  MonitorService,
  type MyMessageSchema,
  type MyTicketSchema,
  type ReadHelpResponseSchema,
  ReadMyTicketResponseSchema,
  TicketState,
  TicketTopic,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi, signedIn } from "../../test-utils.tsx";
import { Help } from "./Help.tsx";
import { Question } from "./Question.tsx";

const day = (n: number) => timestampFromMs(Date.UTC(2027, 0, n, 12));

const ticket = (
  id: string,
  subject: string,
  more: MessageInitShape<typeof MyTicketSchema> = {},
): MessageInitShape<typeof MyTicketSchema> => ({
  id,
  number: `T-${id}`,
  subject,
  topic: TicketTopic.TROUBLE,
  state: TicketState.OPEN,
  customer: "Annas Tulips",
  mine: true,
  askedBy: "Anna",
  createdAt: day(4),
  changedAt: day(5),
  ...more,
});

const annas = {
  customerId: "c1",
  name: "Annas Tulips",
  projects: [
    { id: "p1", name: "shop" },
    { id: "p2", name: "blog" },
  ],
  domains: [{ id: "d1", name: "tulips.de" }],
  bills: [{ id: "b1", name: "INV-7" }],
};

function server(
  help: MessageInitShape<typeof ReadHelpResponseSchema>,
  tickets: MessageInitShape<typeof MyTicketSchema>[] = [],
) {
  const calls = { asked: [] as AskForHelpRequest[], alerts: [] as string[] };
  const now = { refuse: undefined as ConnectError | undefined };
  const transport = createRouterTransport(({ service }) => {
    service(HelpService, {
      readHelp: () => help,
      listMyTickets: () => create(ListMyTicketsResponseSchema, { tickets }),
      askForHelp: (r) => {
        calls.asked.push(r);
        if (now.refuse) throw now.refuse;
        return { id: "t9", number: "T-9" };
      },
    });
    service(HostingService, {
      listAccounts: () => ({
        accounts: [
          { id: "p1", name: "shop" },
          { id: "p2", name: "blog", suspension: { at: day(3) } },
        ],
      }),
    });
    service(MonitorService, {
      listAlerts: (r) => {
        calls.alerts.push(r.accountId);
        return r.accountId !== "p1"
          ? {}
          : {
              alerts: [
                { id: "a1", summary: "shop.de does not answer.", beganAt: day(5) },
                { id: "a2", summary: "It was away.", beganAt: day(1), endedAt: day(2) },
              ],
            };
      },
    });
    service(BackupService, {
      listBackups: (r) => ({
        backups:
          r.accountId === "p1"
            ? [
                { id: "x", state: BackupState.RUNNING },
                { id: "y", state: BackupState.FAILED, endedAt: day(4) },
                { id: "z", state: BackupState.SUCCEEDED, endedAt: day(3) },
              ]
            : [{ id: "w", state: BackupState.SUCCEEDED, endedAt: day(3) }],
      }),
    });
  });
  return { transport, calls, now };
}

/** The one field that is always there. */
const about = () => screen.getByLabelText("What is it about?");
const which = () => screen.queryByLabelText("Which of your things");

describe("asking for help", () => {
  it("shows what one has asked, and what waits for whom", async () => {
    const s = server({ offered: true, host: "Ada Hosting", places: [annas] }, [
      ticket("1", "My site is slow", { state: TicketState.ANSWERED, about: "shop" }),
      ticket("2", "A bill", { mine: false, askedBy: "Max" }),
      ticket("3", "An old one", { state: TicketState.CLOSED }),
    ]);
    const { container } = renderWithApi(<Help />, s.transport);
    const list = await screen.findByRole("list", { name: "Your questions" });
    const [first, second, third] = within(list).getAllByRole("listitem");
    expect(first).toHaveTextContent(/^My site is slow.*, about shopAnswered$/);
    expect(second).toHaveTextContent(/^A bill.*, asked by MaxYour host has it$/);
    // What is closed comes last.
    expect(third).toHaveTextContent(/^An old one.*Closed$/);
    expect(within(list).getByRole("link", { name: "My site is slow" })).toHaveAttribute(
      "href",
      "/panel/help/1",
    );
    expect(screen.getByRole("button", { name: "Ask Ada Hosting" })).toBeVisible();
    expect(screen.getByText("They answer here, and by email.")).toBeVisible();
    await expectAccessible(container);
  });

  it("shows the last few that are closed, and all once somebody asks", async () => {
    const many = Array.from({ length: 8 }, (_, i) =>
      ticket(String(i), `Old ${i}`, { state: TicketState.CLOSED }),
    );
    renderWithApi(<Help />, server({ offered: true, places: [annas] }, many).transport);
    const list = await screen.findByRole("list", { name: "Your questions" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(5);
    fireEvent.click(screen.getByRole("button", { name: "Show 3 more" }));
    expect(within(list).getAllByRole("listitem")).toHaveLength(8);
  });

  it("asks about a project, and says what the host sees already", async () => {
    const s = server({ offered: true, places: [annas] });
    const { container } = renderWithApi(<Help />, s.transport);
    expect(await screen.findByText(/^You have not asked anything yet\./)).toBeVisible();
    fireEvent.change(about(), { target: { value: "It is gone" } });
    // Enter goes on, as the button does.
    fireEvent.submit(screen.getByRole("form", { name: "Ask for help" }));
    expect(screen.getByLabelText("What happened")).toHaveFocus();
    // With two projects, nothing is chosen for them.
    expect(which()).toHaveValue("");
    fireEvent.change(which() as HTMLElement, { target: { value: "project p1" } });
    const sees = await screen.findByText("Your host sees this, too");
    await waitFor(() => {
      const items = within(sees.parentElement as HTMLElement).getAllByRole("listitem");
      expect(items.map((i) => i.textContent)).toEqual([
        expect.stringMatching(/^shop\.de does not answer\. Since Jan 5, 2027/),
        expect.stringMatching(/^The last backup failed, on Jan 4, 2027/),
      ]);
    });
    await expectAccessible(container);
    fireEvent.change(screen.getByLabelText("What happened"), { target: { value: "Since noon." } });
    s.now.refuse = new ConnectError("you have asked very often today", Code.ResourceExhausted);
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByText("You have asked very often today.")).toBeVisible();
    expect(screen.getByLabelText("What happened")).toHaveValue("Since noon.");
    s.now.refuse = undefined;
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(s.calls.asked).toHaveLength(2));
    expect(s.calls.asked[1]).toMatchObject({
      customerId: "c1",
      topic: TicketTopic.TROUBLE,
      projectId: "p1",
      domainId: "",
      billId: "",
      subject: "It is gone",
      text: "Since noon.",
    });
  });

  it("asks about a bill, and tells of a suspended project", async () => {
    const s = server({ offered: true, places: [annas] });
    renderWithApi(<Help />, s.transport);
    fireEvent.click(await screen.findByRole("button", { name: "Ask your host" }));
    fireEvent.change(which() as HTMLElement, { target: { value: "project p2" } });
    expect(await screen.findByText(/^The project is suspended since Jan 3, 2027/)).toBeVisible();
    fireEvent.change(screen.getByLabelText("What kind of question it is"), {
      target: { value: String(TicketTopic.BILLING) },
    });
    fireEvent.change(which() as HTMLElement, { target: { value: "bill b1" } });
    expect(screen.queryByText("Your host sees this, too")).toBeNull();
    fireEvent.change(about(), { target: { value: "x" } });
    fireEvent.change(screen.getByLabelText("What happened"), { target: { value: "y" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(s.calls.asked).toHaveLength(1));
    expect(s.calls.asked[0]).toMatchObject({
      topic: TicketTopic.BILLING,
      projectId: "",
      billId: "b1",
    });
  });

  it("asks for one of several places, also as a guest", async () => {
    const s = server({
      offered: true,
      places: [annas, { name: "wheels", projects: [{ id: "p9", name: "wheels" }] }],
    });
    renderWithApi(<Help />, s.transport);
    fireEvent.click(await screen.findByRole("button", { name: "Ask your host" }));
    fireEvent.change(screen.getByLabelText("For"), { target: { value: "1" } });
    expect(screen.getByLabelText("For")).toHaveDisplayValue("The project wheels");
    expect(which()).toBeNull();
    fireEvent.change(about(), { target: { value: "x" } });
    fireEvent.change(screen.getByLabelText("What happened"), { target: { value: "y" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(s.calls.asked).toHaveLength(1));
    expect(s.calls.asked[0]).toMatchObject({ customerId: "", projectId: "p9" });
  });

  it("has no button once nobody answers here", async () => {
    renderWithApi(<Help />, server({ offered: false, tickets: 1 }, [ticket("1", "x")]).transport);
    expect(await screen.findByText(/^Nobody answers here any more\./)).toBeVisible();
    expect(screen.queryByRole("form", { name: "Ask for help" })).toBeNull();
  });
});

function oneTicket(first: MessageInitShape<typeof MyTicketSchema>, elsewhere = "") {
  let t = first;
  let messages: MessageInitShape<typeof MyMessageSchema>[] = [
    { id: "m1", name: "Anna", text: "Look at http://evil.example/x", at: day(4) },
    {
      id: "m2",
      name: "Ben",
      fromHost: true,
      text: "Read https://help.example/a_(b)?c=1.\n\nIt says how (https://x.example/).",
      at: day(5),
    },
    { id: "m3", name: "", fromHost: true, text: "And “let somebody in”.", at: day(5) },
  ];
  const calls = { answers: [] as string[], closed: 0, rated: [] as [boolean, string][] };
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, {
      user: { email: "anna@example.org", name: "Anna" },
      customers: [{ customerId: "c1", name: "Annas Tulips", permissions: ["people.manage"] }],
    });
    service(HelpService, {
      readHelp: () => ({ offered: true, host: "Ada Hosting" }),
      readMyTicket: () =>
        create(ReadMyTicketResponseSchema, {
          ticket: t,
          messages,
          follows: { id: "t0", number: "T-0" },
        }),
      answerMyTicket: (r) => {
        calls.answers.push(r.text);
        messages = [...messages, { id: `m${messages.length + 1}`, name: "Anna", text: r.text }];
        t = { ...t, state: TicketState.OPEN };
        return { id: elsewhere || r.id };
      },
      closeMyTicket: () => {
        calls.closed++;
        t = { ...t, state: TicketState.CLOSED };
        return {};
      },
      rateMyTicket: (r) => {
        calls.rated.push([r.helped, r.why]);
        t = { ...t, rated: true };
        return {};
      },
    });
  });
  return { transport, calls };
}

describe("a ticket, for whoever asked", () => {
  it("shows what was written, and takes an answer", async () => {
    const s = oneTicket(
      ticket("t1", "My site is slow", { state: TicketState.ANSWERED, about: "shop" }),
    );
    const { container } = renderWithApi(<Question id="t1" />, s.transport);
    expect(await screen.findByRole("heading", { name: "My site is slow" })).toBeVisible();
    expect(screen.getAllByRole("definition").map((d) => d.textContent)).toEqual([
      "shop",
      "Something does not work",
      expect.stringMatching(/^January 4|^today|^yesterday/),
      "You, the owners of Annas Tulips, and your host",
      "T-t1",
    ]);
    const said = within(screen.getByRole("list", { name: "What was written" })).getAllByRole(
      "listitem",
    );
    await waitFor(() => expect(said[0]).toHaveTextContent(/^AYou, /));
    await waitFor(() => expect(said[1]).toHaveTextContent(/^BBen, Ada Hosting, /));
    expect(said[2]).toHaveTextContent(/^AAda Hosting, /);
    // What the host writes has links, without the dots behind them. What others write has none.
    expect(within(said[0] as HTMLElement).queryByRole("link")).toBeNull();
    const links = within(said[1] as HTMLElement).getAllByRole("link");
    expect(links.map((l) => l.getAttribute("href"))).toEqual([
      "https://help.example/a_(b)?c=1",
      "https://x.example/",
    ]);
    expect(said[1]).toHaveTextContent("It says how (https://x.example/).");
    expect(links[0]).toHaveAttribute("rel", "noreferrer");
    expect(screen.getByRole("link", { name: "T-0" })).toHaveAttribute("href", "/panel/help/t0");
    // What the host has named is a click away.
    const named = await screen.findByRole("list", { name: "From the answer" });
    expect(within(named).getByRole("link", { name: "Let somebody in" })).toHaveAttribute(
      "href",
      "/panel/people",
    );
    await expectAccessible(container);
    fireEvent.change(screen.getByLabelText("Your answer"), { target: { value: "Thank you" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByText("Your host has it")).toBeVisible();
    expect(screen.getByLabelText("Your answer")).toHaveValue("");
    expect(s.calls.answers).toEqual(["Thank you"]);
  });

  it("closes, asks once whether it helped, and goes on", async () => {
    const s = oneTicket(ticket("t1", "x"));
    const { container } = renderWithApi(<Question id="t1" />, s.transport);
    fireEvent.click(await screen.findByRole("button", { name: "It is solved" }));
    expect(await screen.findByText("Closed")).toBeVisible();
    expect(s.calls.closed).toBe(1);
    expect(screen.queryByRole("button", { name: "It is solved" })).toBeNull();
    expect(screen.getByLabelText("Is it not done yet?")).toBeVisible();
    fireEvent.click(screen.getByRole("radio", { name: "No" }));
    fireEvent.change(screen.getByLabelText(/^What was missing\?/), { target: { value: "Time" } });
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Say so" }));
    expect(await screen.findByText("Thank you for saying whether it helped.")).toBeVisible();
    expect(s.calls.rated).toEqual([[false, "Time"]]);
    expect(screen.queryByRole("form", { name: "Did that help?" })).toBeNull();
  });
});
