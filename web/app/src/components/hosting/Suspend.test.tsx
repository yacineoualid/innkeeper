// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type Account,
  AccountSchema,
  AccountState,
  type GetCurrentUserResponseSchema,
  GetInstallationResponseSchema,
  HostingService,
  LimitKind,
  LimitsSchema,
  ListAccountsResponseSchema,
  ListPlansResponseSchema,
  PlanService,
  type ResumeAccountRequest,
  ResumeAccountResponseSchema,
  SetProjectLimitsResponseSchema,
  SetupService,
  type SuspendAccountRequest,
  SuspendAccountResponseSchema,
  SuspensionFound,
  SuspensionGround,
  SuspensionKind,
} from "@innkeeper/api";
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ProjectPage } from "../panel/ProjectPage.tsx";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { AccountList } from "./AccountList.tsx";

const project = (
  id: string,
  name: string,
  more: MessageInitShape<typeof AccountSchema> = {},
): Account =>
  create(AccountSchema, {
    id,
    name,
    home: `/home/${name}`,
    nodeName: "web-1",
    state: AccountState.READY,
    limits: create(LimitsSchema, { cpuPercent: 100, memoryBytes: 1n << 30n, processes: 100 }),
    ...more,
  });
const suspension = {
  at: timestampFromDate(new Date("2026-12-26T10:00:00Z")),
  reason: "It gives its visitors harmful files.\nPlease call us.",
  by: "Olive Owner",
  reasons: [
    {
      kind: SuspensionKind.STAFF,
      at: timestampFromDate(new Date("2026-12-26T10:00:00Z")),
      reason: "It gives its visitors harmful files.\nPlease call us.",
      by: "Olive Owner",
    },
  ],
};
const shop = project("a1", "shop", { customerId: "c1", customerName: "Annas Bakery" });
const bikes = project("a2", "bikes", { customerId: "c2", customerName: "Berts Bikes" });
const own = project("a3", "own", { reached: [LimitKind.CPU] });
const bad = project("a4", "bad", {
  customerId: "c1",
  customerName: "Annas Bakery",
  state: AccountState.SUSPENDED,
  suspension,
});

function render(
  accounts: Account[],
  page = <AccountList canManage />,
  me: MessageInitShape<typeof GetCurrentUserResponseSchema> = {
    role: "owner",
    permissions: ["projects.manage", "plans.read"],
  },
  onSuspend?: (req: SuspendAccountRequest) => void,
) {
  const asked: string[] = [];
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, me);
    service(SetupService, {
      getInstallation: () => create(GetInstallationResponseSchema, { features: ["customers"] }),
    });
    service(HostingService, {
      listAccounts: () => create(ListAccountsResponseSchema, { accounts }),
      suspendAccount: (req: SuspendAccountRequest) => {
        onSuspend?.(req);
        asked.push(`suspend ${req.id}${req.silent ? " silently" : ""}: ${req.reason}`);
        if (req.id === "a2") throw new ConnectError("the server is gone", Code.Unavailable);
        return create(SuspendAccountResponseSchema, { told: true });
      },
      resumeAccount: (req: ResumeAccountRequest) => {
        asked.push(`resume ${req.id}${req.silent ? " silently" : ""}`);
        return create(ResumeAccountResponseSchema, {});
      },
    });
    service(PlanService, {
      listPlans: () =>
        create(ListPlansResponseSchema, {
          plans: [
            { id: "p1", name: "Small" },
            { id: "p2", name: "Large" },
          ],
        }),
      setProjectLimits: (req) => {
        asked.push(`plan ${req.planId} for ${req.projectId} with ${req.limits.length} exceptions`);
        return create(SetProjectLimitsResponseSchema, {});
      },
    });
  });
  renderWithApi(<StepUpProvider>{page}</StepUpProvider>, transport);
  return asked;
}

const names = () =>
  screen
    .getAllByRole("listitem")
    .map((li) => li.querySelector("p.font-medium")?.textContent)
    .filter(Boolean);
const click = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));

describe("suspending one account", () => {
  it("asks why, and says so to its owners unless one does not want that", async () => {
    const asked = render([shop, own]);
    fireEvent.click(await screen.findByRole("button", { name: "Suspend shop" }));
    const form = screen.getByRole("form", { name: "Suspend shop" });
    await expectAccessible();
    fireEvent.click(within(form).getByRole("button", { name: "Suspend shop" }));
    expect(within(form).getByLabelText("Why")).toBeInvalid();
    expect(asked).toEqual([]);
    fireEvent.change(within(form).getByLabelText("Why"), { target: { value: "Call us." } });
    fireEvent.click(within(form).getByLabelText("Write to the customer’s owners"));
    fireEvent.click(within(form).getByRole("button", { name: "Suspend shop" }));
    await waitFor(() => expect(asked).toEqual(["suspend a1 silently: Call us."]));
    await waitFor(() => expect(screen.queryByRole("form")).toBeNull());

    // Nobody is behind a project of the host's own.
    click("Suspend own");
    expect(screen.queryByLabelText("Write to the customer’s owners")).toBeNull();
  });

  it("shows why it is, and lets it go on", async () => {
    const asked = render([bad, own]);
    const item = (await screen.findAllByRole("listitem"))[0] as HTMLElement;
    expect(within(item).getByText("Suspended")).toBeInTheDocument();
    expect(item).toHaveTextContent(/It gives its visitors harmful files\.\s*Please call us\./);
    expect(item).toHaveTextContent("By Olive Owner.");
    click("Let it go on: bad");
    click("Let bad go on"); // now in the form
    await waitFor(() => expect(asked).toEqual(["resume a4"]));
  });
});

describe("suspending for the law or the terms", () => {
  it("asks for all that the owners have to hear, and always writes to them", async () => {
    const sent: SuspendAccountRequest[] = [];
    render([shop], undefined, undefined, (r) => sent.push(r));
    fireEvent.click(await screen.findByRole("button", { name: "Suspend shop" }));
    const form = within(screen.getByRole("form", { name: "Suspend shop" }));
    fireEvent.click(form.getByLabelText("Write to the customer’s owners"));
    fireEvent.click(form.getByRole("radio", { name: "It is against the law" }));
    expect(form.queryByLabelText("Write to the customer’s owners")).toBeNull();
    expect(form.getByText(/owners get a letter with all of this/)).toBeVisible();
    await expectAccessible();
    fireEvent.change(form.getByLabelText("What happened"), { target: { value: "A false page." } });
    fireEvent.click(form.getByRole("button", { name: "Suspend shop" }));
    expect(form.getByLabelText("Which law")).toBeInvalid();
    expect(form.getByLabelText("Why it applies")).toBeInvalid();
    expect(sent).toHaveLength(0);
    fireEvent.change(form.getByLabelText("Which law"), { target: { value: "§ 263a StGB" } });
    fireEvent.change(form.getByLabelText("Why it applies"), { target: { value: "It cheats." } });
    fireEvent.click(form.getByRole("radio", { name: "Somebody reported it" }));
    fireEvent.click(form.getByRole("radio", { name: "For good" }));
    fireEvent.click(form.getByRole("button", { name: "Suspend shop" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({
      silent: false,
      reason: "A false page.",
      grounds: {
        ground: SuspensionGround.LAW,
        basis: "§ 263a StGB",
        because: "It cheats.",
        found: SuspensionFound.REPORTED,
        forGood: true,
      },
    });
  });

  it("shows the customer which clause it is, and how it was found", async () => {
    const theirs = project("a4", "bad", {
      state: AccountState.SUSPENDED,
      customerId: "c1",
      permissions: ["hosting.read"],
      suspension: {
        ...suspension,
        reasons: [
          {
            kind: SuspensionKind.STAFF,
            at: suspension.at,
            reason: "It sent 40,000 emails.",
            grounds: {
              ground: SuspensionGround.TERMS,
              basis: "5.2, no spam",
              because: "Nobody asked for them.",
              found: SuspensionFound.PROGRAM,
            },
          },
        ],
      },
    });
    render([theirs], <ProjectPage id="a4" />, { customers: [{ name: "Annas Bakery" }] });
    expect(await screen.findByText(/against the host’s terms: 5\.2, no spam/)).toBeVisible();
    expect(screen.getByText("Nobody asked for them.")).toBeVisible();
    expect(screen.getByText(/A program found it, and a person decided/)).toHaveTextContent(
      "It ends once all is put right.",
    );
  });
});

describe("the list", () => {
  it("is searched, and shows some only", async () => {
    render([shop, bikes, own, bad]);
    await screen.findByText("4 accounts");
    fireEvent.change(screen.getByLabelText("Search"), { target: { value: "annas  BAK" } });
    expect(names()).toEqual(["shop", "bad"]);
    expect(screen.getByText("2 of 4 accounts")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Show"), { target: { value: "suspended" } });
    expect(names()).toEqual(["bad"]);
    fireEvent.change(screen.getByLabelText("Search"), { target: { value: "" } });
    fireEvent.change(screen.getByLabelText("Show"), { target: { value: "limits" } });
    expect(names()).toEqual(["own"]);
    fireEvent.change(screen.getByLabelText("Show"), { target: { value: "problems" } });
    expect(screen.getByText("None of the accounts is like that.")).toBeInTheDocument();
  });

  it("does something to several at once, and says what did not work", async () => {
    const asked = render([shop, bikes, own, bad]);
    fireEvent.click(await screen.findByLabelText("Choose all that are shown"));
    await expectAccessible();
    click("Suspend 3…");
    const form = screen.getByRole("form", { name: "Suspend 3 projects" });
    fireEvent.change(within(form).getByLabelText("Why"), { target: { value: "A flood." } });
    fireEvent.click(within(form).getByRole("button", { name: "Suspend 3 projects" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent("bikes: The server is gone.");
    expect(asked).toEqual(["suspend a1: A flood.", "suspend a2: A flood.", "suspend a3: A flood."]);
  });

  it("gives several a plan, and leaves out what a search hides", async () => {
    const asked = render([shop, bikes, own]);
    fireEvent.click(await screen.findByLabelText("Choose shop"));
    fireEvent.click(screen.getByLabelText("Choose own"));
    fireEvent.click(screen.getByLabelText("Choose bikes"));
    fireEvent.change(screen.getByLabelText("Search"), { target: { value: "annas" } });
    expect(screen.getByRole("button", { name: "Suspend 1…" })).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Search"), { target: { value: "" } });
    fireEvent.click(screen.getByLabelText("Choose bikes"));
    fireEvent.click(await screen.findByRole("button", { name: "Give a plan…" }));
    fireEvent.change(screen.getByLabelText("Plan"), { target: { value: "p2" } });
    click("Give 2 projects this plan");
    await waitFor(() =>
      expect(asked).toEqual([
        "plan p2 for a1 with 0 exceptions",
        "plan p2 for a3 with 0 exceptions",
      ]),
    );
    await waitFor(() => expect(screen.getByLabelText("Choose shop")).not.toBeChecked());
  });

  it("offers none of that to who may only look", async () => {
    render([shop, bad], <AccountList canManage={false} />);
    await screen.findByText("2 accounts");
    expect(screen.queryByRole("checkbox")).toBeNull();
    expect(screen.queryByRole("button", { name: /Suspend|go on/ })).toBeNull();
  });
});

describe("the project's page", () => {
  it("tells its people why, and that they can only look", async () => {
    const theirs = project("a4", "bad", {
      state: AccountState.SUSPENDED,
      suspension: {
        ...suspension,
        by: "",
        reasons: suspension.reasons.map((r) => ({ ...r, by: "" })),
      },
      customerId: "c1",
      permissions: ["hosting.read"],
    });
    render([theirs], <ProjectPage id="a4" />, { customers: [{ name: "Annas Bakery" }] });
    expect(await screen.findByText(/It gives its visitors harmful files/)).toBeInTheDocument();
    expect(await screen.findByText(/change nothing until your host lets it go on/)).toBeVisible();
    expect(screen.queryByText(/Olive/)).toBeNull();
    expect(screen.queryByRole("button", { name: /go on|reason/ })).toBeNull();
    // Once, and not again below the title.
    expect(screen.getAllByText(/say that they are not available/)).toHaveLength(1);
  });

  it("leads those who pay to the bill that is not paid", async () => {
    const reason = "Invoice INV-7 is not paid. The project goes on by itself as soon as it is.";
    const kept = project("a4", "bad", {
      state: AccountState.SUSPENDED,
      customerId: "c1",
      permissions: ["hosting.read", "billing.read", "backups.take"],
      suspension: {
        at: suspension.at,
        reason,
        reasons: [{ kind: SuspensionKind.UNPAID, at: suspension.at, reason }],
      },
    });
    render([kept], <ProjectPage id="a4" />, { customers: [{ name: "Annas Bakery" }] });
    expect(await screen.findByText(reason)).toBeVisible();
    expect(screen.getByText(/change nothing until the bill is paid/)).toBeVisible();
    expect(screen.getByRole("link", { name: "Pay it under Bills" })).toHaveAttribute(
      "href",
      "/panel/bills",
    );
    // Also while they owe something.
    expect(screen.getByRole("link", { name: "download it from its backups" })).toHaveAttribute(
      "href",
      "/panel/projects/a4/backups",
    );
  });

  it("says that a product has ended, and what the staff do to let the project go on", async () => {
    const reason = "The product of this project ended on 22 March 2027.";
    const over = {
      state: AccountState.SUSPENDED,
      customerId: "c1",
      permissions: ["hosting.read", "backups.take"],
      suspension: {
        at: suspension.at,
        reason,
        reasons: [{ kind: SuspensionKind.ENDED, at: suspension.at, reason }],
      },
    };
    render([project("a4", "bad", over)], <ProjectPage id="a4" />, {
      customers: [{ name: "Annas Bakery" }],
    });
    expect(await screen.findByText(/change nothing any more/)).toBeVisible();
    expect(screen.getByRole("link", { name: "download it from its backups" })).toBeVisible();
    cleanup();
    render([project("a4", "bad", over)], <ProjectPage id="a4" />);
    expect(await screen.findByText(/nobody is billed for it/)).toBeVisible();
    expect(screen.getByRole("button", { name: "Let it go on…" })).toBeVisible();
    expect(screen.queryByRole("link", { name: "download it from its backups" })).toBeNull();
  });

  it("does not offer the staff to let it go on while a bill is not paid", async () => {
    const reason = "Invoice INV-7 is not paid.";
    const kept = project("a4", "bad", {
      state: AccountState.SUSPENDED,
      suspension: {
        at: suspension.at,
        reason,
        reasons: [{ kind: SuspensionKind.UNPAID, at: suspension.at, reason }],
      },
    });
    const asked = render([kept], <ProjectPage id="a4" />);
    expect(
      await screen.findByText(/give the customer more time under Bills → Not paid/),
    ).toBeVisible();
    expect(screen.queryByRole("button", { name: "Let it go on…" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Suspend it for something else, too…" }));
    expect(screen.getByLabelText("Why")).toHaveValue("");
    fireEvent.change(screen.getByLabelText("Why"), { target: { value: "Spam" } });
    click("Suspend bad");
    await waitFor(() => expect(asked).toEqual(["suspend a4: Spam"]));
  });

  it("lets the staff suspend it, change the reason, and let it go on", async () => {
    const asked = render([bad], <ProjectPage id="a4" />);
    fireEvent.click(await screen.findByRole("button", { name: "Change the reason…" }));
    const why = screen.getByLabelText("Why");
    expect(why).toHaveValue(suspension.reason);
    fireEvent.change(why, { target: { value: "We are at it." } });
    click("Save the reason");
    await waitFor(() => expect(asked).toEqual(["suspend a4: We are at it."]));
    fireEvent.click(await screen.findByRole("button", { name: "Let it go on…" }));
    click("Let bad go on");
    await waitFor(() => expect(asked).toHaveLength(2));
    expect(asked[1]).toBe("resume a4");
  });
});
