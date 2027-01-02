// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  ComparisonState,
  ComparisonWord,
  GetInstallationResponseSchema,
  GetMoveResponseSchema,
  GetOldServerResponseSchema,
  ListPlansResponseSchema,
  MoveService,
  MoveStand,
  MoveState,
  OldServerService,
  PageDifference,
  PlanService,
  SetupService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { pageWords } from "../../lib/comparisons.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { MovePage } from "./MovePage.tsx";
import { OldServerPage } from "./OldServerPage.tsx";

const at = timestampFromDate(new Date("2027-01-05T10:00:00Z"));

type Got = MessageInitShape<typeof GetMoveResponseSchema>;
type Comparison = NonNullable<NonNullable<Got["move"]>["comparison"]>;

const moved = (
  user: string,
  comparison?: Comparison,
  state = MoveState.MOVED,
  stand = MoveStand.HERE,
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
  ...(comparison ? { comparison } : {}),
});

const worse = {
  state: ComparisonState.COMPARED,
  word: ComparisonWord.WORSE,
  sites: 2,
  sitesDone: 2,
  endedAt: at,
};

function server(
  get: () => Got,
  calls: { compare?: (ids: string[]) => void; accept?: (id: string) => void } = {},
) {
  return createRouterTransport(({ service }) => {
    signedIn(service, { role: "owner", permissions: ["plans.read", "customers.read"] });
    service(SetupService, {
      getInstallation: () => create(GetInstallationResponseSchema, { setupFinished: true }),
    });
    service(PlanService, { listPlans: () => create(ListPlansResponseSchema, {}) });
    service(MoveService, {
      getMove: () => create(GetMoveResponseSchema, get()),
      compareMoves: (req) => {
        calls.compare?.(req.ids);
        return { ids: req.ids };
      },
      acceptComparison: (req) => {
        calls.accept?.(req.id);
        return {};
      },
    });
    service(OldServerService, {
      getOldServer: () =>
        create(GetOldServerResponseSchema, {
          server: { id: "s1", host: "old.example.com", confirmedAt: at, lookedAt: at, accounts: 4 },
          accounts: [
            {
              user: "anna",
              domain: "anna.example",
              move: moved("anna", worse, MoveState.MOVED, MoveStand.NEEDS_SOMEBODY),
            },
            {
              user: "bert",
              domain: "bert.example",
              move: moved("bert", { ...worse, acceptedAt: at }, MoveState.LIVE, MoveStand.LIVE),
            },
            {
              user: "carl",
              domain: "carl.example",
              move: moved("carl", { state: ComparisonState.COMPARING, sites: 1 }),
            },
            { user: "dora", domain: "dora.example" },
          ],
        }),
    });
  });
}

const show = (ui: React.ReactNode, transport: ReturnType<typeof server>) =>
  renderWithApi(<StepUpProvider>{ui}</StepUpProvider>, transport);

describe("ComparisonCard", () => {
  it("shows what is worse here, side by side, and lets somebody accept it", async () => {
    const compare = vi.fn();
    const accept = vi.fn();
    let comparison: Comparison = worse;
    const { container } = show(
      <MovePage id="m-anna" />,
      server(
        () => ({
          move: moved("anna", comparison),
          comparedSites: [
            {
              host: "anna.example",
              word: ComparisonWord.SAME,
              pages: [
                { path: "/", word: ComparisonWord.SAME },
                { path: "/about", word: ComparisonWord.SAME },
              ],
            },
            {
              host: "shop.anna.example",
              word: ComparisonWord.WORSE,
              noCertificate: true,
              pages: [
                { path: "/", word: ComparisonWord.SAME },
                {
                  path: "/tea",
                  word: ComparisonWord.WORSE,
                  differences: [PageDifference.PHP, PageDifference.PARTS, PageDifference.LESS_TEXT],
                  old: {
                    status: 200,
                    title: "Tea",
                    words: 1200,
                    only: ["Green tea from the hills"],
                  },
                  here: {
                    status: 200,
                    title: "Tea",
                    words: 1,
                    php: ["Fatal error: no such function in /home/anna/tea.php on line 3"],
                  },
                  missing: ["/img/pot.png"],
                  missingMore: 2,
                },
              ],
            },
          ],
          comparedMailboxes: [
            { address: "info@anna.example", messages: 12n, oldMessages: 12n },
            { address: "bert@anna.example", messages: 1n, oldMessages: 1203n },
          ],
        }),
        {
          compare: (ids) => {
            compare(ids);
            comparison = { ...worse, state: ComparisonState.COMPARING, sitesDone: 1 };
          },
          accept: (id) => {
            accept(id);
            comparison = { ...worse, acceptedAt: at, acceptedBy: "Olive Owner" };
          },
        },
      ),
    );
    const sites = within(await screen.findByRole("list", { name: "Sites on both servers" }));
    const lamp = within(screen.getByRole("region", { name: "Needs you" }));
    expect(lamp.getByText("One of 4 pages is worse here")).toBeVisible();
    expect(lamp.getByText("shop.anna.example/tea")).toBeVisible();
    expect(screen.getByText("3 of 4 pages are the same")).toBeVisible();
    expect(sites.getByText("2 pages")).toBeInTheDocument();
    expect(
      sites.getByText(/2 pages, 1 not the same · There is no certificate/),
    ).toBeInTheDocument();
    expect(
      sites.getByText(
        "PHP says that something is wrong, and visitors would read it. 3 pictures, styles or scripts are missing. It has 1 word here, and 1,200 there.",
      ),
    ).toBeInTheDocument();
    fireEvent.click(sites.getByText("/tea"));
    const old = within(sites.getByRole("region", { name: "The old server" }));
    expect(old.getByText("1,200 words")).toBeInTheDocument();
    expect(old.getByText("Green tea from the hills")).toBeInTheDocument();
    const here = within(sites.getByRole("region", { name: "This server" }));
    expect(here.getByText(/Fatal error: no such function/)).toBeInTheDocument();
    expect(sites.getByText("and 2 more")).toBeInTheDocument();
    expect(sites.getAllByRole("link", { name: "What visitors see now" })[1]).toHaveAttribute(
      "href",
      "https://shop.anna.example/",
    );
    expect(screen.getAllByText(/1 message here, and 1,203 there/)).toHaveLength(2);
    expect(screen.queryByText("info@anna.example")).not.toBeInTheDocument();
    await expectAccessible(container);

    fireEvent.click(screen.getByRole("button", { name: "It is good enough" }));
    expect(await screen.findByText(/Olive Owner said on/)).toBeInTheDocument();
    expect(screen.getByText("Worse here, accepted")).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Needs you" })).not.toBeInTheDocument();
    expect(accept).toHaveBeenCalledWith("m-anna");

    fireEvent.click(screen.getByRole("button", { name: "Compare again" }));
    expect(await screen.findByText("1 of 2 sites are compared.")).toBeInTheDocument();
    expect(compare).toHaveBeenCalledWith(["m-anna"]);
    expect(screen.getByRole("button", { name: "Compare again" })).toBeDisabled();
  });

  it("says why nothing was compared, and is not there before the account is", async () => {
    let got: Got = {
      move: moved("anna", { state: ComparisonState.FAILED, problem: "The old server is away." }),
      mailProblem: "",
    };
    const first = show(
      <MovePage id="m-anna" />,
      server(() => got),
    );
    expect(await screen.findByText("The old server is away.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Compare them" })).toBeEnabled();
    first.unmount();
    got = { move: moved("anna", undefined, MoveState.MOVING) };
    show(
      <MovePage id="m-anna" />,
      server(() => got),
    );
    expect(await screen.findByText("It is on its way here")).toBeInTheDocument();
    expect(screen.queryByText("The old server and this one")).not.toBeInTheDocument();
  });

  it("compares many from the list of accounts", async () => {
    const compare = vi.fn();
    const { container } = show(
      <OldServerPage id="s1" />,
      server(() => ({}), { compare }),
    );
    const list = within(await screen.findByRole("table", { name: "Accounts" }));
    expect(list.getByText("Something is worse here")).toBeInTheDocument();
    expect(list.getByText("Here, and is being compared")).toBeInTheDocument();
    await expectAccessible(container);
    // One that is live can still be compared.
    fireEvent.click(list.getByRole("checkbox", { name: "Choose anna" }));
    fireEvent.click(list.getByRole("checkbox", { name: "Choose bert" }));
    fireEvent.click(list.getByRole("checkbox", { name: "Choose carl" }));
    fireEvent.click(screen.getByRole("button", { name: "Compare 2" }));
    await waitFor(() => expect(compare).toHaveBeenCalledWith(["m-anna", "m-bert"]));
    expect(await screen.findByText("They are compared, a few at a time.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: "Need you 1" }));
    expect(list.getAllByRole("row")).toHaveLength(2);
  });
});

describe("pageWords", () => {
  it("has a sentence for each difference", () => {
    const words = (d: PageDifference, more = {}) =>
      pageWords({
        $typeName: "innkeeper.moves.v1.ComparedPage",
        path: "/",
        word: ComparisonWord.DIFFERENT,
        differences: [d],
        missing: [],
        missingMore: 0,
        ...more,
      }).join(" ");
    expect(words(PageDifference.NO_ANSWER, { here: { status: 500 } })).toBe(
      "This server answers with the error 500.",
    );
    expect(words(PageDifference.NO_ANSWER, { here: { status: 0, problem: "it was late" } })).toBe(
      "This server shows nothing: it was late.",
    );
    expect(words(PageDifference.TO, { here: { to: "a.example/x" }, old: { to: "" } })).toBe(
      "Visitors are sent to a.example/x.",
    );
    expect(words(PageDifference.TO, { here: { to: "" }, old: { to: "b.example/" } })).toBe(
      "The old server sends visitors to b.example/.",
    );
    expect(words(PageDifference.BETTER)).toBe("It works here, and not on the old server.");
  });
});
