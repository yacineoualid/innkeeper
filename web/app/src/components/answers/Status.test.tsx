// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type DeleteStatusEntryRequest,
  type DeskEntrySchema,
  type JudgeFaultRequest,
  type ReadStatusDeskResponseSchema,
  type SaveFaultRequest,
  type SaveStatusSettingsRequest,
  type SaveWorkRequest,
  type SayOnStatusRequest,
  StatusEditorService,
  type StatusEntrySchema,
  StatusPart,
  StatusService,
  StatusState,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { toField } from "../../lib/localTime.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { StatusNotices } from "./Status.tsx";
import { StatusDesk } from "./StatusDesk.tsx";

const minutes = (n: number) => timestampFromDate(new Date(Date.now() + n * 60_000));

type Entry = MessageInitShape<typeof StatusEntrySchema>;
type Desk = MessageInitShape<typeof DeskEntrySchema>;

const fault: Entry = {
  id: "f",
  serverId: "s1",
  server: "Server 1",
  parts: [StatusPart.EMAIL, StatusPart.SITES],
  state: StatusState.AWAY,
  beganAt: minutes(-60),
  words: [
    {
      at: minutes(-50),
      texts: [
        { language: "en", text: "We look." },
        { language: "de", text: "Wir sehen nach." },
      ],
    },
    { at: minutes(-10), texts: [{ language: "de", text: "Gefunden." }] },
  ],
};
const work: Entry = {
  id: "w",
  work: true,
  parts: [StatusPart.SITES],
  state: StatusState.AWAY,
  beganAt: minutes(60),
  endsAt: minutes(120),
  words: [{ at: minutes(-99), texts: [{ language: "en", text: "New disks." }] }],
};

afterEach(() => vi.restoreAllMocks());

describe("how things are, in the panel", () => {
  const panel = (entries: Entry[]) =>
    renderWithApi(
      <StatusNotices />,
      createRouterTransport(({ service }) => {
        service(StatusService, {
          readStatus: () => ({ shown: true, url: "https://x.example/status/", entries }),
        });
      }),
    );

  it("shows what concerns somebody, with the last words in their language", async () => {
    vi.spyOn(navigator, "languages", "get").mockReturnValue(["en"]);
    const { container } = panel([
      { ...fault, concernsYou: true },
      { ...work, concernsYou: true },
      { ...work, id: "n", beganAt: minutes(-1), parts: [StatusPart.PANEL], concernsYou: true },
      { ...fault, id: "o", parts: [StatusPart.DATABASES] },
    ]);
    expect(await screen.findByText("Websites, Email: away")).toBeVisible();
    // The last words are there in German only.
    expect(screen.getByText("Gefunden.")).toHaveAttribute("lang", "de");
    expect(screen.queryByText("We look.")).toBeNull();
    expect(screen.getByText("Planned work: Websites")).toBeVisible();
    expect(screen.getByText("We are working on it: The panel")).toBeVisible();
    expect(screen.queryByText(/Databases/)).toBeNull();
    expect(screen.getAllByRole("link", { name: "Status page" })[0]).toHaveAttribute(
      "href",
      "https://x.example/status/",
    );
    await expectAccessible(container);
  });
});

function desk(more: MessageInitShape<typeof ReadStatusDeskResponseSchema> = {}) {
  const calls = {
    settings: [] as SaveStatusSettingsRequest[],
    faults: [] as SaveFaultRequest[],
    work: [] as SaveWorkRequest[],
    said: [] as SayOnStatusRequest[],
    judged: [] as JudgeFaultRequest[],
    deleted: [] as DeleteStatusEntryRequest[],
  };
  const now = { refuse: undefined as ConnectError | undefined };
  const transport = createRouterTransport(({ service }) => {
    signedIn(service);
    service(StatusEditorService, {
      readStatusDesk: () => ({
        shown: true,
        byItself: true,
        url: "https://x.example/status/",
        servers: [
          {
            id: "s1",
            hostName: "alpha.host.example",
            shownAs: "Server 1",
            parts: [StatusPart.SITES, StatusPart.EMAIL],
            customers: 3,
          },
          {
            id: "s2",
            hostName: "beta.host.example",
            name: "Munich",
            shownAs: "Munich",
            parts: [StatusPart.SITES, StatusPart.DATABASES],
          },
        ],
        common: [StatusPart.PANEL],
        emails: true,
        ...more,
      }),
      saveStatusSettings: (r) => {
        calls.settings.push(r);
        return {};
      },
      saveFault: (r) => {
        if (now.refuse) throw now.refuse;
        calls.faults.push(r);
        return {};
      },
      saveWork: (r) => {
        calls.work.push(r);
        return {};
      },
      sayOnStatus: (r) => {
        calls.said.push(r);
        return {};
      },
      judgeFault: (r) => {
        calls.judged.push(r);
        return {};
      },
      deleteStatusEntry: (r) => {
        calls.deleted.push(r);
        return {};
      },
    });
  });
  const { container } = renderWithApi(
    <StepUpProvider>
      <StatusDesk />
    </StepUpProvider>,
    transport,
  );
  return { calls, now, container };
}

const list = (name: string) => within(screen.getByRole("list", { name })).getAllByRole("listitem");
const click = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

describe("the status page's desk", () => {
  it("offers a page where there is none", async () => {
    const { calls, container } = desk({ shown: false });
    expect(await screen.findByText("There is no status page")).toBeVisible();
    expect(screen.queryByRole("button", { name: "Plan work…" })).toBeNull();
    await expectAccessible(container);
    type("alpha.host.example", "Berlin");
    fireEvent.click(screen.getByLabelText("What Innkeeper finds stands there by itself"));
    click("Show a status page");
    await waitFor(() => expect(calls.settings).toHaveLength(1));
    expect(calls.settings[0]).toMatchObject({
      shown: true,
      byItself: false,
      names: { s1: "Berlin", s2: "Munich" },
    });
  });

  it("has what goes on, what comes and what was", async () => {
    const entries: Desk[] = [
      { entry: work, shown: true, email: true },
      { entry: fault, shown: true, found: true },
      {
        entry: { ...fault, id: "g", serverId: "gone", endsAt: minutes(-5), words: [] },
        found: true,
        falseAlarm: true,
        shown: true,
      },
    ];
    const { calls, container } = desk({ entries });
    expect(await screen.findByRole("link", { name: "Open the status page" })).toHaveAttribute(
      "href",
      "https://x.example/status/",
    );
    expect(list("What goes on")[0]).toHaveTextContent(
      /^Websites, Email on alpha.host.exampleAwaySince .*, found by Innkeeper.*We look\.Wir sehen nach\..*Gefunden\./,
    );
    expect(list("Planned work")[0]).toHaveTextContent(
      /^Websites on all serversWorkFrom .* until .*, customers hear of it by email a week before/,
    );
    expect(list("The last 90 days")[0]).toHaveTextContent(
      /^Websites, Email on a server that is goneAwayA false alarm/,
    );
    // What Innkeeper found is not deleted: it would find it again.
    expect(screen.getAllByRole("button", { name: /^Delete it…/ }).map((b) => b.ariaLabel)).toEqual([
      "Delete it…: Websites on all servers",
    ]);
    await expectAccessible(container);
    click("It is a false alarm");
    await waitFor(() =>
      expect(calls.judged[0]).toMatchObject({ id: "f", shown: true, falseAlarm: true }),
    );
    click("It was no false alarm");
    await waitFor(() =>
      expect(calls.judged[1]).toMatchObject({ id: "g", shown: true, falseAlarm: false }),
    );
    click("Settings");
    click("Take the page away");
    await waitFor(() => expect(calls.settings[0]?.shown).toBe(false));
  });

  it("puts on the page what waits for that", async () => {
    const { calls } = desk({ byItself: false, entries: [{ entry: fault, found: true }] });
    expect(await screen.findByText("Not on the page")).toBeVisible();
    click("Put it on the page");
    await waitFor(() =>
      expect(calls.judged[0]).toMatchObject({ id: "f", shown: true, falseAlarm: false }),
    );
  });

  it("takes down what is wrong, with what is there on a server", async () => {
    const { calls, now, container } = desk();
    fireEvent.click(await screen.findByRole("button", { name: "Something is wrong…" }));
    const save = screen.getByRole("button", { name: "Put it on the page" });
    expect(save).toBeDisabled();
    expect(screen.queryByLabelText("Databases")).toBeNull();
    fireEvent.click(screen.getByLabelText("Email"));
    fireEvent.click(screen.getByLabelText("Websites"));
    // Another server has no email, so that is left out.
    fireEvent.change(screen.getByLabelText("Where"), { target: { value: "s2" } });
    fireEvent.click(screen.getByLabelText("The panel"));
    fireEvent.click(screen.getByLabelText("It is away"));
    type("What you know in German", " Wir sehen nach. ");
    await expectAccessible(container);
    now.refuse = new ConnectError("choose a server", Code.InvalidArgument);
    fireEvent.click(save);
    expect(await screen.findByText("Choose a server.")).toBeVisible();
    now.refuse = undefined;
    fireEvent.click(save);
    await waitFor(() => expect(calls.faults).toHaveLength(1));
    expect(calls.faults[0]).toMatchObject({
      id: "",
      serverId: "s2",
      parts: [StatusPart.SITES, StatusPart.PANEL],
      state: StatusState.AWAY,
      texts: [{ language: "de", text: " Wir sehen nach. " }],
    });
    expect(calls.faults[0]?.beganAt).toBeUndefined();
    await waitFor(() => expect(screen.queryByRole("form")).toBeNull());
  });

  it("changes a fault, and says more about it", async () => {
    const { calls } = desk({ entries: [{ entry: fault, shown: true }] });
    fireEvent.click(
      await screen.findByRole("button", {
        name: "Change it…: Websites, Email on alpha.host.example",
      }),
    );
    expect(screen.queryByLabelText("What you know in English")).toBeNull();
    fireEvent.click(screen.getByLabelText("Email"));
    click("Save");
    await waitFor(() => expect(calls.faults).toHaveLength(1));
    expect(calls.faults[0]).toMatchObject({ id: "f", parts: [StatusPart.SITES] });
    // Its beginning is kept to the second.
    expect(calls.faults[0]?.beganAt).toBeUndefined();

    fireEvent.click(await screen.findByRole("button", { name: /^Say something about it…/ }));
    expect(screen.getByLabelText("What you know in English")).toBeRequired();
    fireEvent.click(screen.getByLabelText("It is over"));
    expect(screen.getByLabelText("What you know in English")).not.toBeRequired();
    type("What you know in English", "Done.");
    click("Put it on the page");
    await waitFor(() => expect(calls.said).toHaveLength(1));
    expect(calls.said[0]).toMatchObject({
      id: "f",
      over: true,
      texts: [{ language: "en", text: "Done." }],
    });
    fireEvent.click(await screen.findByRole("button", { name: /^Delete it…/ }));
    expect(screen.queryByLabelText(/^Tell them/)).toBeNull();
    click("Delete it");
    await waitFor(() => expect(calls.deleted[0]).toMatchObject({ id: "f", tell: false }));
  });

  it("plans work, for all servers too", async () => {
    const { calls, container } = desk();
    fireEvent.click(await screen.findByRole("button", { name: "Plan work…" }));
    fireEvent.change(screen.getByLabelText("Where"), { target: { value: "" } });
    fireEvent.click(screen.getByLabelText("Databases"));
    type("From", "2030-02-01T01:00");
    type("Until", "2030-02-01T03:00");
    const english = screen.getByLabelText("What you do, and what one notices in English");
    expect(english).toBeRequired();
    fireEvent.change(english, { target: { value: "New disks." } });
    expect(screen.getByLabelText("Tell the customers there by email")).toBeChecked();
    await expectAccessible(container);
    click("Save");
    await waitFor(() => expect(calls.work).toHaveLength(1));
    expect(calls.work[0]).toMatchObject({
      id: "",
      serverId: "",
      parts: [StatusPart.DATABASES],
      texts: [{ language: "en", text: "New disks." }],
      email: true,
      again: false,
    });
    expect(toField(calls.work[0]?.beginsAt)).toBe("2030-02-01T01:00");
    expect(toField(calls.work[0]?.endsAt)).toBe("2030-02-01T03:00");
  });

  it("asks whether those who have a letter get another one", async () => {
    const sent: Desk = {
      entry: work,
      shown: true,
      email: true,
      emailedAt: minutes(-99),
      emailedCustomers: 1,
    };
    const { calls } = desk({ entries: [sent] });
    expect(await screen.findByText(/, sent to one customer on /)).toBeVisible();
    click("Change it…: Websites on all servers");
    expect(screen.getByLabelText("What you do, and what one notices in English")).toHaveValue(
      "New disks.",
    );
    expect(screen.getByLabelText("Send them a new letter")).toBeChecked();
    click("Save");
    await waitFor(() => expect(calls.work[0]).toMatchObject({ id: "w", email: true, again: true }));
    fireEvent.click(await screen.findByRole("button", { name: /^Delete it…/ }));
    expect(screen.getByLabelText("Tell them by email that it does not take place")).toBeChecked();
    click("Delete it");
    await waitFor(() => expect(calls.deleted[0]).toMatchObject({ id: "w", tell: true }));
  });

  it("does without emails and without a choice of servers", async () => {
    const { calls } = desk({
      emails: false,
      servers: [{ id: "s1", hostName: "alpha", parts: [StatusPart.SITES] }],
      entries: [{ entry: { ...fault, words: [] }, shown: true }],
    });
    fireEvent.click(await screen.findByRole("button", { name: "Plan work…" }));
    expect(screen.queryByLabelText("Where")).toBeNull();
    expect(screen.getByLabelText("Tell the customers there by email")).toBeDisabled();
    fireEvent.click(screen.getByLabelText("Websites"));
    type("From", "2030-02-01T01:00");
    type("Until", "2030-02-01T03:00");
    type("What you do, and what one notices in English", "x");
    click("Save");
    await waitFor(() => expect(calls.work[0]).toMatchObject({ serverId: "s1", email: false }));
  });
});
