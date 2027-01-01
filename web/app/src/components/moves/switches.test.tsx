// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { durationFromMs, timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  DomainPlace,
  GetInstallationResponseSchema,
  type GetLetterResponseSchema,
  GetMoveResponseSchema,
  type GetOldServerResponseSchema,
  type GetSwitchResponseSchema,
  ListPlansResponseSchema,
  MoveService,
  MoveStand,
  MoveState,
  OldServerService,
  PlanService,
  type SendLettersRequest,
  SetupService,
  SwitchJob,
  SwitchObstacleKind,
  type SwitchOverRequest,
  SwitchSchema,
  SwitchService,
  SwitchState,
  SwitchStep,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { describeSwitch, pauseWords } from "../../lib/switches.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { MovePage } from "./MovePage.tsx";
import { OldServerPage } from "./OldServerPage.tsx";

const at = timestampFromDate(new Date("2026-12-05T10:00:00Z"));

type Got = MessageInitShape<typeof GetSwitchResponseSchema>;
type Sw = MessageInitShape<typeof SwitchSchema>;

const moved = (
  user: string,
  sw?: Sw,
  state = MoveState.MOVED,
  stand = state === MoveState.LIVE ? MoveStand.LIVE : MoveStand.HERE,
) => ({
  stand,
  id: `m-${user}`,
  accountName: user,
  archive: user,
  domain: `${user}.example`,
  oldServerId: "s1",
  oldServerHost: "old.example.com",
  projectId: `p-${user}`,
  projectName: user,
  fetchedAt: at,
  state,
  ...(sw ? { switch: sw } : {}),
});

const over: Sw = {
  job: SwitchJob.SWITCH,
  state: SwitchState.DONE,
  here: true,
  led: true,
  switchedAt: at,
  readAt: at,
  paused: durationFromMs(64_000),
};

interface Calls {
  over?: (req: SwitchOverRequest) => { id: string; why: string }[];
  letters?: (req: SendLettersRequest) => { id: string; why: string }[];
  did?: (what: string, ids: string[]) => void;
}

function server(
  get: () => Got & { state?: MoveState },
  calls: Calls = {},
  more: {
    letter?: MessageInitShape<typeof GetLetterResponseSchema>;
    old?: MessageInitShape<typeof GetOldServerResponseSchema>;
  } = {},
) {
  return createRouterTransport(({ service }) => {
    signedIn(service, { role: "owner", permissions: ["plans.read", "customers.read"] });
    service(SetupService, {
      getInstallation: () => create(GetInstallationResponseSchema, { setupFinished: true }),
    });
    service(PlanService, { listPlans: () => create(ListPlansResponseSchema, {}) });
    service(MoveService, {
      getMove: () => {
        const { switch: s, state } = get();
        return create(GetMoveResponseSchema, { move: moved("anna", s, state) });
      },
    });
    const did = (what: string, ids: string[]) => {
      calls.did?.(what, ids);
      return { ids };
    };
    service(SwitchService, {
      getSwitch: () => {
        const { state: _, ...rest } = get();
        return rest;
      },
      readRecords: (r) => did("read", r.ids),
      getReady: (r) => did("ready", r.ids),
      cancelSwitches: (r) => did("cancel", r.ids),
      lookAgain: (r) => did("look", r.ids),
      leadAgain: (r) => {
        did("lead", [r.id]);
        return {};
      },
      goBack: (r) => {
        did("back", [r.id]);
        return {};
      },
      goOnWithSwitches: (r) => {
        did("on", [r.oldServerId]);
        return {};
      },
      switchOver: (r) => {
        const held = calls.over?.(r) ?? [];
        return { ids: r.ids.filter((id) => !held.some((h) => h.id === id)), held };
      },
      sendLetters: (r) => {
        const held = calls.letters?.(r) ?? [];
        return { ids: r.ids.filter((id) => !held.some((h) => h.id === id)), held };
      },
      getLetter: () => more.letter ?? {},
      countWritten: () => ({
        since: at,
        files: 3n,
        examples: ["public_html/uploads/a.jpg"],
        databases: ["anna_shop"],
        mailboxes: [{ address: "info@anna.example", messages: 1n }],
      }),
    });
    service(OldServerService, { getOldServer: () => more.old ?? {} });
  });
}

const show = (ui: React.ReactNode, transport: ReturnType<typeof server>) =>
  renderWithApi(<StepUpProvider>{ui}</StepUpProvider>, transport);

describe("SwitchCard", () => {
  it("shows what a switch changes, and switches over now or at a time", async () => {
    const did = vi.fn();
    const asked: SwitchOverRequest[] = [];
    let held = [{ id: "m-anna", why: "The project is suspended." }];
    const { container } = show(
      <MovePage id="m-anna" />,
      server(
        () => ({
          switch: {
            job: SwitchJob.READY,
            state: SwitchState.DONE,
            readAt: at,
            readyAt: at,
            noticedAt: at,
          },
          obstacles: [
            {
              kind: SwitchObstacleKind.NO_CERTIFICATE,
              text: "There is no certificate here yet for shop.anna.example.",
            },
          ],
          records: [
            { name: "anna.example", type: "A", before: "192.0.2.7", after: "203.0.113.5" },
            { name: "mail.anna.example", type: "AAAA", before: "2001:db8::7" },
          ],
          elsewhere: ["second.example"],
        }),
        {
          did,
          over: (r) => {
            asked.push(r);
            return held;
          },
        },
      ),
    );
    const records = await screen.findByRole("list", {
      name: "What changes in the DNS on old.example.com",
    });
    const [first, last] = within(records).getAllByRole("listitem");
    expect(first).toHaveTextContent("A anna.example" + "Now: 192.0.2.7" + "Then: 203.0.113.5");
    expect(last).toHaveTextContent("Now: 2001:db8::7" + "Then: taken out");
    expect(screen.getByText(/Everybody has noticed by now/)).toBeVisible();
    expect(screen.getByText(/DNS of second.example is elsewhere/)).toBeVisible();
    expect(screen.getByText(/no certificate here yet/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Get ready again" }));
    await waitFor(() => expect(did).toHaveBeenCalledWith("ready", ["m-anna"]));

    fireEvent.click(await screen.findByRole("button", { name: "Switch anna over" }));
    const dialog = await screen.findByRole("dialog", { name: "Switch anna over?" });
    await expectAccessible(dialog);
    expect(within(dialog).queryByRole("checkbox")).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "Switch over now" }));
    expect(await within(dialog).findByText("The project is suspended.")).toBeVisible();
    expect(asked[0]).toMatchObject({ ids: ["m-anna"], overwrite: false });
    expect(asked[0]?.notBefore).toBeUndefined();

    held = [];
    fireEvent.click(within(dialog).getByRole("radio", { name: "At a time" }));
    const time = within(dialog).getByLabelText("Time");
    fireEvent.change(time, { target: { value: "2020-01-01T02:00" } });
    expect(within(dialog).getByText("Choose a time that is still to come.")).toBeVisible();
    expect(within(dialog).getByRole("button", { name: "Switch over then" })).toBeDisabled();
    fireEvent.change(time, { target: { value: "2090-01-01T02:00" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Switch over then" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const when = asked[1]?.notBefore;
    expect(when && timestampDate(when)).toEqual(new Date("2090-01-01T02:00"));
  });

  it("does not let somebody switch over what is worse here, and asks before it overwrites", async () => {
    const asked: SwitchOverRequest[] = [];
    let obstacles: Got["obstacles"] = [
      { kind: SwitchObstacleKind.WORSE, stops: true, text: "A site is worse here." },
    ];
    const gone = { job: SwitchJob.BACK, state: SwitchState.DONE, readAt: at, backAt: at };
    const get = () => ({ switch: gone, obstacles });
    const { unmount } = show(<MovePage id="m-anna" />, server(get));
    expect(await screen.findByText("A site is worse here.")).toBeVisible();
    expect(screen.getByRole("button", { name: "Switch anna over" })).toBeDisabled();
    expect(screen.getByText("No record on old.example.com has to change.")).toBeVisible();
    unmount();

    obstacles = [
      { kind: SwitchObstacleKind.WAS_LIVE, stops: true, text: "The project was live here." },
    ];
    show(
      <MovePage id="m-anna" />,
      server(get, {
        over: (r) => {
          asked.push(r);
          return [];
        },
      }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Switch anna over" }));
    const dialog = await screen.findByRole("dialog");
    const go = within(dialog).getByRole("button", { name: "Switch over now" });
    expect(go).toBeDisabled();
    fireEvent.click(
      within(dialog).getByRole("checkbox", { name: "Overwrite what was written here" }),
    );
    fireEvent.click(go);
    await waitFor(() => expect(asked[0]?.overwrite).toBe(true));
  });

  it("shows the steps while it goes on, and stops it until the project is open", async () => {
    const did = vi.fn();
    let s: Sw = {
      job: SwitchJob.SWITCH,
      state: SwitchState.RUNNING,
      step: SwitchStep.LAST_COPY,
    };
    const { container, unmount } = show(
      <MovePage id="m-anna" />,
      server(() => ({ switch: s }), { did }),
    );
    const steps = await screen.findByRole("list", { name: "Steps" });
    expect(within(steps).getAllByLabelText("Done")).toHaveLength(3);
    expect(within(steps).getByText("Make the last copy").closest("li")).toHaveAttribute(
      "aria-current",
      "step",
    );
    // What else could be done with the project waits meanwhile.
    expect(screen.queryByRole("button", { name: "Go live" })).toBeNull();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Stop, and have the old site go on" }));
    await waitFor(() => expect(did).toHaveBeenCalledWith("cancel", ["m-anna"]));
    unmount();

    s = { ...s, step: SwitchStep.RECORDS, here: true };
    show(
      <MovePage id="m-anna" />,
      server(() => ({ switch: s, state: MoveState.LIVE })),
    );
    await screen.findByRole("list", { name: "Steps" });
    expect(screen.queryByRole("button", { name: /Stop/ })).toBeNull();
  });

  it("says what became of it, what was written since, and goes back", async () => {
    const did = vi.fn();
    const { container } = show(
      <MovePage id="m-anna" />,
      server(
        () => ({
          state: MoveState.LIVE,
          switch: {
            ...over,
            state: SwitchState.FAILED,
            problem: "The record of anna.example could not be changed.",
          },
          sites: [{ siteId: "x", name: "anna.example", ledAt: at }],
          lookedAt: at,
          domains: [
            {
              name: "anna.example",
              servers: DomainPlace.OLD,
              web: DomainPlace.HERE,
              hasMail: true,
              mail: DomainPlace.OLD,
            },
            { name: "second.example", servers: DomainPlace.ELSE, web: DomainPlace.HERE },
          ],
        }),
        { did },
      ),
    );
    expect(await screen.findByText(/For 1 minute and 4 seconds, visitors read/)).toBeVisible();
    expect(screen.getByText(/could not be changed/)).toBeVisible();
    expect(screen.getByText(/Last visitors by way of it: anna.example/)).toBeVisible();
    const [first, second] = within(
      screen.getByRole("list", { name: "Where its domains lead" }),
    ).getAllByRole("listitem");
    expect(first).toHaveTextContent(
      "Still needs the old server " +
        "site: here · mail: the old server · name servers: the old server",
    );
    expect(second).toHaveTextContent("Needs the old server no more");
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Look again" }));
    await waitFor(() => expect(did).toHaveBeenCalledWith("look", ["m-anna"]));
    fireEvent.click(await screen.findByRole("button", { name: "Try that again" }));
    await waitFor(() => expect(did).toHaveBeenCalledWith("lead", ["m-anna"]));

    fireEvent.click(await screen.findByRole("button", { name: "Go back" }));
    const dialog = await screen.findByRole("dialog", { name: "Go back to old.example.com?" });
    expect(
      await within(dialog).findByText("3 files, such as public_html/uploads/a.jpg"),
    ).toBeVisible();
    expect(within(dialog).getByText("the database anna_shop")).toBeVisible();
    expect(within(dialog).getByText("1 message in info@anna.example")).toBeVisible();
    await expectAccessible(dialog);
    fireEvent.click(within(dialog).getByRole("button", { name: "Go back" }));
    await waitFor(() => expect(did).toHaveBeenCalledWith("back", ["m-anna"]));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("shows the letter, lets somebody change it, and sends it", async () => {
    const sent: SendLettersRequest[] = [];
    let why = "The customer has no owner who could read it.";
    show(
      <MovePage id="m-anna" />,
      server(
        () => ({
          state: MoveState.LIVE,
          switch: over,
          letterNeeded: true,
          customerName: "Müller",
        }),
        {
          letters: (r) => {
            sent.push(r);
            return why ? [{ id: "m-anna", why }] : [];
          },
        },
        {
          letter: {
            needed: true,
            subject: "Your project has moved",
            text: "Please change this.",
            customerName: "Müller",
          },
        },
      ),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Read the letter" }));
    const dialog = await screen.findByRole("dialog", { name: "The letter" });
    const text = await within(dialog).findByLabelText("Text");
    expect(text).toHaveValue("Please change this.");
    await expectAccessible(dialog);
    fireEvent.change(text, { target: { value: "Dear Anna" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Send it to Müller" }));
    expect(await within(dialog).findByText(why)).toBeVisible();
    expect(sent[0]).toMatchObject({
      ids: ["m-anna"],
      subject: "Your project has moved",
      text: "Dear Anna",
    });
    why = "";
    fireEvent.click(within(dialog).getByRole("button", { name: "Send it to Müller" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
});

describe("the switches of an old server", () => {
  it("switches many over at once, and says who still needs the server", async () => {
    const did = vi.fn();
    const asked: SwitchOverRequest[] = [];
    const letters: SendLettersRequest[] = [];
    const waiting = { job: SwitchJob.SWITCH, state: SwitchState.WAITING, notBefore: at };
    const failed = { job: SwitchJob.SWITCH, state: SwitchState.FAILED, problem: "No Apache." };
    const { container } = show(
      <OldServerPage id="s1" />,
      server(
        () => ({}),
        {
          did,
          over: (r) => {
            asked.push(r);
            return [{ id: "m-bert", why: "A site is worse here." }];
          },
          letters: (r) => {
            letters.push(r);
            return [{ id: "m-emil", why: "The project has no customer." }];
          },
        },
        {
          old: {
            server: {
              id: "s1",
              host: "old.example.com",
              nodeName: "host1",
              confirmedAt: at,
              lookedAt: at,
              accounts: 5,
              switchesHeld: true,
            },
            accounts: [
              {
                user: "anna",
                domain: "anna.example",
                move: moved("anna", failed, MoveState.MOVED, MoveStand.NEEDS_SOMEBODY),
              },
              { user: "bert", domain: "bert.example", move: moved("bert") },
              {
                user: "carl",
                domain: "carl.example",
                move: moved("carl", waiting, MoveState.MOVED, MoveStand.SWITCHING),
              },
              { user: "dora", domain: "dora.example" },
              { user: "emil", domain: "emil.example", move: moved("emil", over, MoveState.LIVE) },
            ],
            need: {
              accounts: 4,
              led: 1,
              domains: 2,
              leadingThere: 1,
              onItsNameServers: 2,
              untoldRecords: ["m-emil", "m-else"],
            },
          },
        },
      ),
    );
    const list = await screen.findByRole("table", { name: "Accounts" });
    expect(within(list).getByText("Its switch did not work")).toBeVisible();
    expect(within(list).getByText("No Apache.")).toBeVisible();
    expect(within(list).getByText(/^Switched over on /)).toBeVisible();
    expect(within(list).getByText("Live here")).toBeVisible();
    expect(within(list).getByRole("checkbox", { name: "Choose emil" })).toBeDisabled();
    await expectAccessible(container);

    for (const n of ["anna", "bert", "carl"]) {
      fireEvent.click(within(list).getByRole("checkbox", { name: `Choose ${n}` }));
    }
    fireEvent.click(screen.getByRole("button", { name: "Cancel its switch" }));
    await waitFor(() => expect(did).toHaveBeenCalledWith("cancel", ["m-carl"]));
    await screen.findByText("It is cancelled.");
    for (const n of ["anna", "bert"]) {
      fireEvent.click(within(list).getByRole("checkbox", { name: `Choose ${n}` }));
    }
    fireEvent.click(screen.getByRole("button", { name: "Get 2 ready for the switch" }));
    await waitFor(() => expect(did).toHaveBeenCalledWith("ready", ["m-anna", "m-bert"]));
    await screen.findByText(/Their DNS records get ready/);
    for (const n of ["anna", "bert"]) {
      fireEvent.click(within(list).getByRole("checkbox", { name: `Choose ${n}` }));
    }
    fireEvent.click(screen.getByRole("button", { name: "Switch 2 over…" }));
    const dialog = await screen.findByRole("dialog", { name: "Switch 2 accounts over?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Switch over now" }));
    expect(await screen.findByText("bert: A site is worse here.")).toBeVisible();
    expect(screen.getByText("1 account is switched over.")).toBeVisible();
    expect(asked[0]?.ids).toEqual(["m-anna", "m-bert"]);

    fireEvent.click(screen.getByRole("button", { name: "Go on with the others" }));
    await waitFor(() => expect(did).toHaveBeenCalledWith("on", ["s1"]));

    expect(screen.getByText("4 accounts that are not live here.")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Write to 2 customers about that" }));
    expect(await screen.findByText("emil: The project has no customer.")).toBeVisible();
    expect(screen.getByText(/1 customer has a letter/)).toBeVisible();
    expect(letters[0]?.ids).toEqual(["m-emil", "m-else"]);
  });

  it("says when nobody needs it any more", async () => {
    show(
      <OldServerPage id="s1" />,
      server(
        () => ({}),
        {},
        {
          old: {
            server: { id: "s1", host: "old.example.com", confirmedAt: at, lookedAt: at },
            accounts: [
              { user: "emil", domain: "emil.example", move: moved("emil", over, MoveState.LIVE) },
            ],
            need: { led: 1, domains: 1, ledAt: at },
          },
        },
      ),
    );
    expect(await screen.findByText("Nobody, as far as Innkeeper can see")).toBeVisible();
    expect(screen.getByText(/The last visitor came by way of it on/)).toBeVisible();
  });
});

describe("the words of a switch", () => {
  const words = (s: Sw) => describeSwitch(create(SwitchSchema, s))?.label;
  it("says where it is in a few of them", () => {
    expect(describeSwitch(undefined)).toBeUndefined();
    expect(words({ job: SwitchJob.READ, state: SwitchState.DONE })).toBeUndefined();
    expect(words({ job: SwitchJob.READY, state: SwitchState.RUNNING, readyAt: at })).toBe("Ready");
    expect(words({ job: SwitchJob.SWITCH, state: SwitchState.WAITING })).toBe(
      "Waits for its switch",
    );
    expect(words({ job: SwitchJob.SWITCH, state: SwitchState.RUNNING })).toBe("Is switched over");
    expect(
      words({ job: SwitchJob.SWITCH, state: SwitchState.RUNNING, step: SwitchStep.FREE }),
    ).toBe("The old site goes on");
    expect(words({ ...over, state: SwitchState.FAILED, led: false })).toBe("Not led on");
    expect(words({ job: SwitchJob.BACK, state: SwitchState.DONE, backAt: at })).toBe("Gone back");
  });
  it("says how long a site was paused", () => {
    const paused = (ms: number) => pauseWords(create(SwitchSchema, { paused: durationFromMs(ms) }));
    expect(paused(41_200)).toBe("41 seconds");
    expect(paused(120_000)).toBe("2 minutes");
    expect(paused(61_000)).toBe("1 minute and 1 second");
    expect(pauseWords(create(SwitchSchema, {}))).toBe("");
  });
});
