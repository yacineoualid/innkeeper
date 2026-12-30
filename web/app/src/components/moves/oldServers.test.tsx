// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  CustomerService,
  GetInstallationResponseSchema,
  GetMoveResponseSchema,
  GetOldServerResponseSchema,
  ListCustomersResponseSchema,
  ListNodesResponseSchema,
  ListOldServersResponseSchema,
  ListPlansResponseSchema,
  MoveNews,
  MovePart,
  MoveService,
  MoveState,
  NodeRole,
  NodeService,
  OldAccountNoteKind,
  OldServerSchema,
  OldServerService,
  OldServerTrouble,
  PlanService,
  SetupService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { describeOldServer, find, packageWords, shortWords } from "../../lib/oldServers.ts";
import * as files from "../../lib/saveFile.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { MovePage } from "./MovePage.tsx";
import { OldServerList } from "./OldServerList.tsx";
import { OldServerPage } from "./OldServerPage.tsx";

const at = timestampFromDate(new Date("2027-01-05T10:00:00Z"));

const connected = {
  id: "s1",
  nodeId: "n1",
  nodeName: "main",
  host: "old.example.com",
  port: 22,
  keyLine: 'restrict,from="203.0.113.5" ssh-ed25519 AAAA innkeeper',
  fingerprint: "SHA256:abc",
  keyKind: "ED25519",
  software: "OpenSSH_8.0",
  confirmedAt: at,
  lookedAt: at,
  panel: "cPanel 11.130",
  accounts: 4,
  atOnce: 2,
};

const here = (user: string, state: MoveState, more = {}) => ({
  id: `m-${user}`,
  accountName: user,
  archive: user,
  oldServerId: "s1",
  oldServerHost: "old.example.com",
  state,
  ...more,
});

const page = {
  server: connected,
  roomBytes: 50n << 30n,
  packages: [
    {
      name: "small",
      accounts: 3,
      diskMegabytes: 5120n,
      addonDomains: 2n,
      mailboxes: 1n,
      databases: -1n,
    },
    {
      name: "large",
      accounts: 1,
      diskMegabytes: -1n,
      addonDomains: -1n,
      mailboxes: -1n,
      databases: -1n,
      planId: "p2",
      planName: "Large",
    },
  ],
  accounts: [
    {
      user: "anna",
      domain: "anna.example",
      domains: ["shop.anna.example"],
      package: "small",
      owner: "root",
      bytes: 3n << 30n,
      phpVersions: ["8.2"],
    },
    {
      user: "bert",
      domain: "bert.example",
      package: "large",
      bytes: 1n << 30n,
      notes: [
        { kind: OldAccountNoteKind.DECIDE, text: "bert.example is here already." },
        { kind: OldAccountNoteKind.KNOW, text: "It belongs to the reseller reese." },
      ],
    },
    {
      user: "carl",
      domain: "carl.example",
      package: "large",
      bytes: 9n << 30n,
      move: here("carl", MoveState.MOVED, { projectId: "p1", projectName: "carl", fetchedAt: at }),
    },
    {
      user: "dora",
      domain: "dora.example",
      package: "large",
      bytes: 2n << 30n,
      move: here("dora", MoveState.MOVING, { projectId: "p2", at: "files", bytesRead: 1n << 20n }),
    },
  ],
};

type Page = MessageInitShape<typeof GetOldServerResponseSchema>;

function server(
  now: () => Page,
  calls: Record<string, (req: unknown) => unknown> = {},
  plans = true,
) {
  return createRouterTransport(({ service }) => {
    signedIn(service, { role: "owner", permissions: ["plans.read", "customers.read"] });
    service(SetupService, {
      getInstallation: () =>
        create(GetInstallationResponseSchema, {
          setupFinished: true,
          features: plans ? ["customers"] : [],
        }),
    });
    service(PlanService, {
      listPlans: () =>
        create(ListPlansResponseSchema, {
          plans: [
            { id: "p1", name: "Small" },
            { id: "p2", name: "Large" },
          ],
        }),
    });
    service(CustomerService, {
      listCustomers: () =>
        create(ListCustomersResponseSchema, { customers: [{ id: "c1", name: "Anna Smith" }] }),
    });
    service(NodeService, {
      listNodes: () =>
        create(ListNodesResponseSchema, {
          nodes: [
            { id: "n1", name: "main", roles: [NodeRole.WEB] },
            { id: "n2", name: "names", roles: [NodeRole.DNS] },
          ],
        }),
    });
    const said = (name: string) => (req: unknown) => {
      const out = calls[name]?.(req);
      return (out ?? {}) as Record<string, never>;
    };
    service(OldServerService, {
      listOldServers: () =>
        create(ListOldServersResponseSchema, {
          servers: now().server ? [now().server as typeof connected] : [],
        }),
      getOldServer: () => create(GetOldServerResponseSchema, now()),
      connectOldServer: said("connect"),
      meetOldServer: said("meet"),
      confirmOldServer: said("confirm"),
      lookAtOldServer: said("look"),
      changeOldServer: said("change"),
      choosePlan: said("plan"),
      makePlans: said("make"),
      bringAccounts: said("bring"),
      fetchChanges: said("changes"),
      saveOldServerReport: said("report"),
      forgetOldServer: said("forget"),
    });
    service(MoveService, {
      getMove: () => create(GetMoveResponseSchema, (calls.move?.({}) ?? {}) as object),
      goLive: said("live"),
    });
  });
}

const show = (ui: React.ReactNode, transport: ReturnType<typeof server>) =>
  renderWithApi(<StepUpProvider>{ui}</StepUpProvider>, transport);

describe("OldServerList", () => {
  it("lists old servers, and connects one", async () => {
    const connect = vi.fn(() => ({ server: { id: "s2" } }));
    const { container } = show(
      <OldServerList />,
      server(() => page, { connect }),
    );
    const row = within(await screen.findByRole("list", { name: "Old servers" }));
    expect(row.getByRole("link", { name: "old.example.com" })).toHaveAttribute(
      "href",
      "/console/moves/from/s1",
    );
    expect(row.getByText("cPanel 11.130 · 4 accounts · to main")).toBeInTheDocument();
    expect(row.getByText("Connected")).toBeInTheDocument();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Connect" }));
    fireEvent.change(await screen.findByLabelText("Its name or address"), {
      target: { value: " third.example " },
    });
    // There is one server for websites, so there is nothing to choose.
    expect(screen.queryByLabelText("Its accounts come to")).not.toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "Connect it" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Connect it" }));
    await waitFor(() => expect(connect).toHaveBeenCalledTimes(1));
    expect(connect.mock.calls[0]).toMatchObject([
      { nodeId: "n1", host: "third.example", port: 22 },
    ]);
  });
});

describe("OldServerPage", () => {
  it("connects in two steps", async () => {
    const confirm = vi.fn();
    let now: Page = {
      server: { ...connected, confirmedAt: undefined, lookedAt: undefined, accounts: 0 },
    };
    const { container } = show(
      <OldServerPage id="s1" />,
      server(() => now, {
        confirm: (req) => {
          confirm(req);
          now = { server: { ...connected, looking: true } };
        },
      }),
    );
    expect(await screen.findByLabelText("Line for authorized_keys")).toHaveValue(connected.keyLine);
    expect(screen.getByLabelText("Command for the fingerprint")).toHaveValue(
      "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub",
    );
    expect(screen.getByText("SHA256:abc")).toBeInTheDocument();
    expect(screen.queryByText("What is there")).not.toBeInTheDocument();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "It is the same: go on" }));
    expect(await screen.findByText(/Innkeeper asks for the accounts/)).toBeInTheDocument();
    expect(confirm.mock.calls[0]?.[0]).toMatchObject({ id: "s1", fingerprint: "SHA256:abc" });
  });

  it("says what is wrong, and what to do", async () => {
    const meet = vi.fn();
    const look = vi.fn();
    let now: Page = {
      server: {
        ...connected,
        confirmedAt: undefined,
        fingerprint: "",
        keyKind: "",
        trouble: OldServerTrouble.AWAY,
        problem: "Nobody answers.",
      },
    };
    const calls = { meet, look };
    const first = show(
      <OldServerPage id="s1" />,
      server(() => now, calls),
    );
    expect(await screen.findByText("Nobody answers.")).toBeInTheDocument();
    expect(screen.getByText("It has not answered yet.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Ask it again" }));
    await waitFor(() => expect(meet).toHaveBeenCalledTimes(1));
    first.unmount();

    now = {
      ...page,
      server: {
        ...connected,
        trouble: OldServerTrouble.NOT_LET_IN,
        problem: "The old server does not let us in.",
        paused: true,
      },
    };
    const { container } = show(
      <OldServerPage id="s1" />,
      server(() => now, calls),
    );
    expect(await screen.findByText("The old server does not let us in.")).toBeInTheDocument();
    expect(screen.getByText("Does not let us in")).toBeInTheDocument();
    expect(screen.getByLabelText("Line for authorized_keys")).toHaveValue(connected.keyLine);
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Try it again" }));
    await waitFor(() => expect(look).toHaveBeenCalledTimes(1));
  });

  it("finds, chooses and brings accounts", async () => {
    const bring = vi.fn();
    const changes = vi.fn();
    const plan = vi.fn();
    const make = vi.fn();
    let now: Page = page;
    const { container } = show(
      <OldServerPage id="s1" />,
      server(() => now, {
        bring,
        changes,
        plan,
        make: (req) => {
          make(req);
          now = {
            ...page,
            packages: page.packages.map((p) => ({ ...p, planId: p.planId ?? "p1" })),
          };
        },
      }),
    );
    const list = within(await screen.findByRole("list", { name: "Accounts" }));
    expect(list.getAllByRole("listitem")).toHaveLength(4);
    expect(list.getByText("anna.example and 1 more")).toBeInTheDocument();
    expect(list.getByText("3.0 GiB · small · PHP 8.2")).toBeInTheDocument();
    expect(list.getByText("bert.example is here already.")).toBeInTheDocument();
    expect(list.getByText("its files are being fetched, 1.0 MiB")).toBeInTheDocument();
    expect(list.getByRole("checkbox", { name: "Choose dora" })).toBeDisabled();
    expect(list.getByRole("link", { name: "Show it: carl" })).toHaveAttribute(
      "href",
      "/console/moves/m-carl",
    );
    await expectAccessible(container);

    // carl is here: what has changed can be fetched. The others can come.
    fireEvent.click(screen.getByRole("checkbox", { name: "Choose all 3 of these" }));
    expect(screen.getByRole("button", { name: "Fetch what has changed for 1" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "Bring 2 accounts here" }));
    expect(
      await screen.findByText(/Say first which plan the accounts of this package get: small/),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Put them into the queue" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Not now" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());

    const packages = within(screen.getByRole("list", { name: "Packages" }));
    expect(
      packages.getByText("3 accounts · 5 GB, 2 addon domains, 1 mailbox, any number of databases"),
    ).toBeInTheDocument();
    fireEvent.change(packages.getByLabelText("Plan for large"), { target: { value: "-" } });
    await waitFor(() => expect(plan).toHaveBeenCalledTimes(1));
    expect(plan.mock.calls[0]?.[0]).toMatchObject({ package: "large", planId: "" });
    fireEvent.click(await screen.findByRole("button", { name: "Make a plan for small" }));
    await waitFor(() => expect(packages.getByLabelText("Plan for small")).toHaveValue("p1"));
    expect(make.mock.calls[0]?.[0]).toMatchObject({ packages: ["small"] });

    fireEvent.click(screen.getByRole("button", { name: "Bring 2 accounts here" }));
    fireEvent.change(await screen.findByLabelText("Customer"), { target: { value: "c1" } });
    fireEvent.change(screen.getByLabelText("Time zone of their jobs"), {
      target: { value: "Europe/Paris" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Put them into the queue" }));
    expect(await screen.findByText("2 accounts are in the queue.")).toBeInTheDocument();
    expect(bring.mock.calls[0]?.[0]).toMatchObject({
      id: "s1",
      users: ["anna", "bert"],
      customerId: "c1",
      timeZone: "Europe/Paris",
    });

    fireEvent.click(list.getByRole("checkbox", { name: "Choose carl" }));
    fireEvent.click(screen.getByRole("button", { name: "Fetch what has changed for 1" }));
    await waitFor(() => expect(changes.mock.calls[0]?.[0]).toMatchObject({ users: ["carl"] }));

    fireEvent.change(screen.getByLabelText("Find"), { target: { value: "SHOP anna" } });
    expect(list.getAllByRole("listitem")).toHaveLength(1);
    fireEvent.change(screen.getByLabelText("Find"), { target: { value: "nobody" } });
    expect(screen.getByText("There is no such account.")).toBeInTheDocument();
  });

  it("changes how they come, and forgets the server", async () => {
    const change = vi.fn();
    const forget = vi.fn((): unknown => {
      throw new ConnectError("accounts are on their way from there", Code.FailedPrecondition);
    });
    show(
      <OldServerPage id="s1" />,
      server(() => page, { change, forget }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Pause" }));
    await waitFor(() =>
      expect(change.mock.calls[0]?.[0]).toMatchObject({ paused: true, atOnce: 2 }),
    );
    const save = screen.getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    fireEvent.change(screen.getByLabelText("Accounts at once"), { target: { value: "4" } });
    fireEvent.change(screen.getByLabelText(/Speed in MB a second/), { target: { value: "20 MB" } });
    fireEvent.click(save);
    await waitFor(() =>
      expect(change.mock.calls[1]?.[0]).toMatchObject({
        paused: false,
        atOnce: 4,
        megabytesPerSecond: 20,
      }),
    );
    await waitFor(() =>
      expect(
        screen.getByRole("switch", { name: /Fetch what has changed each night/ }),
      ).toBeEnabled(),
    );
    fireEvent.click(screen.getByRole("switch", { name: /Fetch what has changed each night/ }));
    await waitFor(() => expect(change.mock.calls[2]?.[0]).toMatchObject({ nightly: true }));
    fireEvent.click(screen.getByRole("button", { name: "Forget this server" }));
    fireEvent.click(await screen.findByRole("button", { name: "Forget it" }));
    expect(await screen.findByText("Accounts are on their way from there.")).toBeInTheDocument();
  });

  it("asks nothing about plans where there are none", async () => {
    const plan = vi.fn();
    show(
      <OldServerPage id="s1" />,
      server(() => page, { plan }, false),
    );
    fireEvent.click(await screen.findByRole("button", { name: "That is fine" }));
    await waitFor(() => expect(plan).toHaveBeenCalledTimes(1));
    expect(plan.mock.calls[0]?.[0]).toMatchObject({ package: "small", planId: "" });
    expect(screen.queryByText("Packages become plans")).not.toBeInTheDocument();
  });

  it("writes a report without names, which is read before it is saved", async () => {
    const save = vi.spyOn(files, "saveText").mockImplementation(() => {});
    const report = vi.fn(() => {
      if (report.mock.calls.length === 1) throw new ConnectError("it is away", Code.Unavailable);
      return { fileName: "old-server.md", text: "# How it went\n\n- Accounts: 4" };
    });
    const { container } = show(
      <OldServerPage id="s1" />,
      server(() => page, { report }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Write the report" }));
    expect(await screen.findByText(/^It is away/i)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save it" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Write the report" }));
    expect(await screen.findByRole("region", { name: "The report" })).toHaveTextContent(
      "- Accounts: 4",
    );
    expect(report.mock.calls.at(-1)).toMatchObject([{ id: "s1" }]);
    expect(save).not.toHaveBeenCalled();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Save it" }));
    expect(save).toHaveBeenCalledWith("old-server.md", "# How it went\n\n- Accounts: 4");
    save.mockRestore();
  });

  it("has nothing to report before anybody came", async () => {
    show(
      <OldServerPage id="s1" />,
      server(() => ({ ...page, accounts: page.accounts.slice(0, 2) })),
    );
    expect(await screen.findByText("What is there")).toBeInTheDocument();
    expect(screen.queryByText("How it went, without names")).not.toBeInTheDocument();
  });
});

describe("MovePage of an old server's account", () => {
  const moved = here("carl", MoveState.MOVED, {
    domain: "carl.example",
    projectId: "p1",
    projectName: "carl",
    fetchedAt: at,
  });

  it("fetches what has changed, and says what came", async () => {
    const changes = vi.fn();
    let move: object = moved;
    let extra: object = {};
    const { container } = show(
      <MovePage id="m-carl" />,
      server(() => page, {
        changes: (req) => {
          changes(req);
          move = { ...moved, state: MoveState.MOVING, again: true, at: "mail" };
        },
        move: () => ({ move, report: { files: 3n, folders: 1n }, ...extra }),
      }),
    );
    expect(await screen.findByRole("link", { name: "old.example.com" })).toHaveAttribute(
      "href",
      "/console/moves/from/s1",
    );
    expect(screen.getByText(/This is how it was there/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Fetch what has changed" }));
    expect(await screen.findByText("It gets what has changed")).toBeInTheDocument();
    expect(screen.getByText("Its mail is being fetched from old.example.com.")).toBeInTheDocument();
    expect(screen.getByText("Gets changes")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Go live" })).not.toBeInTheDocument();
    expect(changes.mock.calls[0]?.[0]).toMatchObject({ id: "s1", users: ["carl"] });
    move = { ...moved, problem: "The copying broke off." };
    extra = {
      changes: [
        {
          part: MovePart.MAIL,
          name: "new@carl.example",
          news: MoveNews.NEW,
          text: "It has its password.",
          noticedAt: at,
        },
        { part: MovePart.JOBS, name: "tick", news: MoveNews.GONE, noticedAt: at },
      ],
      againReport: {
        files: 5n,
        bytes: 2048n,
        databases: [
          { name: "carl_a", same: true },
          { name: "carl_b", tables: 2 },
        ],
        mailboxes: [{ address: "x@carl.example", messages: 1200n, newMessages: 7n }],
      },
    };
    expect(
      await screen.findByText("The copying broke off.", undefined, { timeout: 5000 }),
    ).toBeInTheDocument();
    const since = within(screen.getByRole("list", { name: "What has changed there since" }));
    expect(since.getByText("new@carl.example")).toBeInTheDocument();
    expect(since.getByText("New")).toBeInTheDocument();
    expect(since.getByText("Gone there")).toBeInTheDocument();
    expect(since.getByText(/^Mail · /)).toBeInTheDocument();
    expect(screen.getByText("What came the last time")).toBeInTheDocument();
    expect(screen.getByText("What came the first time")).toBeInTheDocument();
    expect(screen.getByText("One database had changed, and was loaded again.")).toBeInTheDocument();
    expect(screen.getByText("One database is as the last time.")).toBeInTheDocument();
    expect(
      screen.getByText(
        "One mailbox has what is on the old server: 1,200 messages, of which 7 came now.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Go live" })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("begins with what was chosen in the queue", async () => {
    show(
      <MovePage id="m-bert" />,
      server(() => page, {
        move: () => ({
          move: here("bert", MoveState.LOOKED, { domain: "bert.example" }),
          choices: {
            projectName: "bert",
            planId: "p2",
            customerId: "c1",
            timeZone: "Europe/Paris",
          },
          undecided: true,
          lines: [],
        }),
      }),
    );
    expect(await screen.findByText("Waits for you")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByLabelText("Plan")).toHaveValue("p2"));
    await waitFor(() => expect(screen.getByLabelText("Customer")).toHaveValue("c1"));
  });
});

describe("what is said of old servers", () => {
  it("puts what is wrong first", () => {
    const s = (more: object) =>
      describeOldServer(create(OldServerSchema, { ...connected, ...more })).label;
    expect(s({})).toBe("Connected");
    expect(s({ confirmedAt: undefined })).toBe("To be compared");
    expect(s({ looking: true })).toBe("Being looked at");
    expect(s({ paused: true })).toBe("Paused");
    expect(s({ counts: [{ state: MoveState.WAITING, accounts: 2 }] })).toBe("Accounts are coming");
    expect(s({ looking: true, trouble: OldServerTrouble.NO_ROOM })).toBe("No room here");
  });
  it("sorts and filters accounts", () => {
    const all = create(GetOldServerResponseSchema, page).accounts;
    const names = (...args: [string, Parameters<typeof find>[2], Parameters<typeof find>[3]]) =>
      find(all, ...args).map((a) => a.user);
    expect(names("", "all", "size")).toEqual(["carl", "anna", "dora", "bert"]);
    expect(names("large", "all", "name")).toEqual(["bert", "carl", "dora"]);
    expect(names("", "coming", "name")).toEqual(["dora"]);
    expect(names("", "here", "domain")).toEqual(["carl"]);
    expect(names("", "there", "name")).toEqual(["anna", "bert"]);
    expect(all.map((a) => a.user)).toEqual(["anna", "bert", "carl", "dora"]);
  });
  it("knows sizes and stages", () => {
    const small = create(GetOldServerResponseSchema, page).packages[0];
    expect(small && packageWords(small)).toBe(
      "5 GB, 2 addon domains, 1 mailbox, any number of databases",
    );
    const m = (state: MoveState, more = {}) =>
      shortWords(
        create(GetOldServerResponseSchema, { accounts: [{ move: { state, ...more } }] }).accounts[0]
          ?.move as never,
      );
    // The badge says that it waits.
    expect(m(MoveState.WAITING)).toBe("");
    expect(m(MoveState.LOOKING, { at: "packing" })).toBe("is being packed over there");
    expect(m(MoveState.LIVE)).toBe("");
    expect(timestampDate(at).getUTCHours()).toBe(10);
  });
});
