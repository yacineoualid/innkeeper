// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport, type Transport } from "@connectrpc/connect";
import {
  CustomerService,
  GetInstallationResponseSchema,
  type GetMoveRequest,
  GetMoveResponseSchema,
  ListCustomersResponseSchema,
  ListMovesResponseSchema,
  ListPlansResponseSchema,
  MovePart,
  MoveSchema,
  MoveService,
  MoveState,
  MoveWord,
  PlanService,
  SetupService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { MoveList } from "./MoveList.tsx";
import { MovePage } from "./MovePage.tsx";

const renderHere = (ui: ReactNode, transport: Transport) =>
  renderWithApi(<StepUpProvider>{ui}</StepUpProvider>, transport);

const anna = {
  id: "m1",
  nodeId: "n1",
  archive: "cpmove-anna.tar.gz",
  accountName: "anna",
  domain: "example.com",
};

const list = {
  folders: [
    {
      nodeId: "n1",
      nodeName: "main",
      folder: "/var/lib/innkeeper/agent/arrivals",
      archives: [
        { name: "cpmove-anna.tar.gz", bytes: 5n << 20n },
        { name: "cpmove-bob.tar.gz.part00001", bytes: 1n << 30n, parts: 3 },
      ],
    },
    { nodeId: "n2", nodeName: "other", problem: "The server is not connected." },
  ],
  moves: [
    { ...anna, state: MoveState.LOOKED },
    {
      ...anna,
      id: "m0",
      archive: "old.tar",
      projectId: "p0",
      projectName: "olga",
      state: MoveState.LIVE,
    },
  ],
};

function server(
  move: (req: GetMoveRequest) => MessageInitShape<typeof GetMoveResponseSchema>,
  calls: Record<string, (req: unknown) => void> = {},
) {
  return createRouterTransport(({ service }) => {
    signedIn(service, { role: "owner", permissions: ["plans.read", "customers.read"] });
    service(SetupService, {
      getInstallation: () =>
        create(GetInstallationResponseSchema, { setupFinished: true, features: ["customers"] }),
    });
    service(PlanService, {
      listPlans: () =>
        create(ListPlansResponseSchema, {
          plans: [
            { id: "small", name: "Small" },
            { id: "large", name: "Large" },
          ],
        }),
    });
    service(CustomerService, {
      listCustomers: () =>
        create(ListCustomersResponseSchema, { customers: [{ id: "c1", name: "Anna Smith" }] }),
    });
    const said = (name: string) => (req: unknown) => {
      calls[name]?.(req);
      return {};
    };
    service(MoveService, {
      listMoves: () => create(ListMovesResponseSchema, list),
      getMove: (req) => create(GetMoveResponseSchema, move(req)),
      lookIntoArchive: said("look"),
      startMove: said("start"),
      tryAgain: said("again"),
      giveUp: said("giveUp"),
      goLive: said("live"),
      deleteArchive: said("delete"),
    });
  });
}

describe("MoveList", () => {
  it("shows the archives of each server, and what became of others", async () => {
    const look = vi.fn();
    const gone = vi.fn();
    const { container } = renderHere(
      <MoveList />,
      server(() => ({}), { look, delete: gone }),
    );
    const rows = within(await screen.findByRole("list", { name: "Archives on main" }));
    expect(rows.getByText("5.0 MiB · anna, example.com")).toBeInTheDocument();
    expect(rows.getByText("Not begun")).toBeInTheDocument();
    expect(rows.getByRole("link", { name: /Show the list for cpmove-anna/ })).toHaveAttribute(
      "href",
      "/console/moves/m1",
    );
    expect(rows.getByText("1.0 GiB · in 3 parts")).toBeInTheDocument();
    expect(screen.getByText("The server is not connected.")).toBeInTheDocument();
    const done = within(screen.getByRole("list", { name: "Moved here" }));
    expect(done.getByRole("link", { name: "olga" })).toHaveAttribute("href", "/console/moves/m0");
    expect(done.queryByText("anna")).not.toBeInTheDocument();
    await expectAccessible(container);

    fireEvent.click(rows.getByRole("button", { name: "Delete cpmove-bob.tar.gz.part00001" }));
    fireEvent.click(await screen.findByRole("button", { name: "Delete it" }));
    await waitFor(() =>
      expect(gone.mock.calls[0]?.[0]).toMatchObject({
        nodeId: "n1",
        archive: "cpmove-bob.tar.gz.part00001",
      }),
    );
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: "Delete it" })).not.toBeInTheDocument(),
    );
    fireEvent.click(
      rows.getByRole("button", { name: "Look into it: cpmove-bob.tar.gz.part00001" }),
    );
    await waitFor(() => expect(look).toHaveBeenCalledTimes(1));
  });
});

describe("MovePage", () => {
  it("makes the list anew for what somebody chooses, and starts the move with it", async () => {
    const start = vi.fn();
    const asked: GetMoveRequest[] = [];
    const { container } = renderHere(
      <MovePage id="m1" />,
      server(
        (req) => {
          asked.push(req);
          const c = req.choices;
          if (c?.projectName === "bad name") {
            throw new ConnectError("a name has 3 to 16 characters", Code.InvalidArgument);
          }
          const out = c?.leaveOut.includes("example.net") ?? false;
          return {
            move: { ...anna, state: MoveState.LOOKED },
            choices: { projectName: c?.projectName || "anna" },
            undecided: !out,
            lines: [
              {
                part: MovePart.SITES,
                name: "example.com",
                word: MoveWord.COMES,
                text: "In public_html.",
              },
              out
                ? {
                    part: MovePart.SITES,
                    name: "example.net",
                    word: MoveWord.STAYS,
                    text: "You left it out.",
                  }
                : {
                    part: MovePart.SITES,
                    name: "example.net",
                    word: MoveWord.DECIDE,
                    text: "The project bobby has it.",
                  },
              { part: MovePart.SITES, name: "*.example.com", word: MoveWord.STAYS },
              { part: MovePart.JOBS, name: "cron", word: MoveWord.COMES },
            ],
          };
        },
        { start },
      ),
    );
    const go = await screen.findByRole("button", { name: "Move anna here" });
    expect(screen.getByLabelText("Name of the project")).toHaveValue("anna");
    const lamp = within(await screen.findByRole("region", { name: "Needs you" }));
    expect(lamp.getByText("One thing has to be decided")).toBeVisible();
    expect(lamp.getByText("The project bobby has it.")).toBeVisible();
    expect(go).toBeDisabled();
    // What stays behind anyway is not left out.
    expect(
      screen.queryByRole("button", { name: "Leave it out: *.example.com" }),
    ).not.toBeInTheDocument();
    await waitFor(() => expect(screen.getByLabelText("Plan")).toHaveValue("small"));
    await expectAccessible(container);

    fireEvent.click(screen.getByRole("button", { name: "Leave it out: example.net" }));
    expect(await screen.findByText("You left it out.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Take it along: example.net" })).toBeInTheDocument();

    // A name that is none leaves the list there, and says so.
    fireEvent.change(screen.getByLabelText("Name of the project"), {
      target: { value: "bad name" },
    });
    expect(go).toBeDisabled();
    expect(await screen.findByRole("alert")).toHaveTextContent("A name has 3 to 16 characters.");
    expect(screen.getByLabelText("Name of the project")).toHaveValue("bad name");
    expect(go).toBeDisabled();

    fireEvent.change(screen.getByLabelText("Name of the project"), { target: { value: "anna2" } });
    fireEvent.change(screen.getByLabelText("Customer"), { target: { value: "c1" } });
    fireEvent.change(screen.getByLabelText("Plan"), { target: { value: "large" } });
    fireEvent.change(screen.getByLabelText("Time zone of its jobs"), {
      target: { value: "Europe/Paris" },
    });
    await waitFor(() => expect(go).toBeEnabled());
    expect(asked.at(-1)?.choices).toMatchObject({ projectName: "anna2", customerId: "c1" });
    fireEvent.click(go);
    await waitFor(() => expect(start).toHaveBeenCalledTimes(1));
    expect(start.mock.calls[0]?.[0]).toMatchObject({
      id: "m1",
      choices: {
        projectName: "anna2",
        customerId: "c1",
        planId: "large",
        timeZone: "Europe/Paris",
        leaveOut: ["example.net"],
      },
    });
  });

  it("shows how far it is", async () => {
    renderHere(
      <MovePage id="m1" />,
      server(() => ({
        move: {
          ...anna,
          state: MoveState.MOVING,
          at: "files",
          bytesRead: 1n << 20n,
          bytes: 1n << 21n,
          projectId: "p1",
          projectName: "anna",
        },
      })),
    );
    expect(
      await screen.findByText(/The server unpacks the files. 1.0 MiB of 2.0 MiB/),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Go live" })).not.toBeInTheDocument();
  });

  it("says what came of it, and goes live", async () => {
    const live = vi.fn();
    let state = MoveState.MOVED;
    const { container } = renderHere(
      <MovePage id="m1" />,
      server(
        () => ({
          move: { ...anna, state, projectId: "p1", projectName: "anna" },
          lines: [{ part: MovePart.SITES, name: "example.com", word: MoveWord.COMES }],
          report: {
            files: 12n,
            folders: 3n,
            bytes: 4096n,
            databases: [
              { name: "anna_shop", tables: 2, expectedTables: 2 },
              { name: "anna_old", tables: 1, expectedTables: 2 },
            ],
            users: [
              { name: "anna_shop", found: true },
              { name: "anna_old", files: ["public_html/old.php"] },
            ],
            names: [
              { from: "old_blog", to: "anna_blog" },
              { from: "anna_x", to: "anna_y", count: 7n, files: ["a.php", "b.php"] },
            ],
            mailboxes: [
              { address: "info@example.com", messages: 1200n, bytes: 5000n },
              { address: "bert@example.com", messages: 3n, bytes: 5000n },
              { address: "old@example.com", messages: 2n, problem: "One was cut short." },
            ],
          },
        }),
        {
          live: () => {
            live();
            state = MoveState.LIVE;
          },
        },
      ),
    );
    expect(
      await screen.findByText("12 files in 3 folders came along, 4.0 KiB in all."),
    ).toBeInTheDocument();
    expect(screen.getByText("One database is here whole.")).toBeInTheDocument();
    expect(screen.getByText(/It has 1 table here, and 2 in the archive/)).toBeInTheDocument();
    expect(screen.getByText(/public_html\/old.php/)).toBeInTheDocument();
    expect(screen.getByText("Change these names in the settings of the sites")).toBeInTheDocument();
    expect(screen.getByText("old_blog").closest("li")).toHaveTextContent(
      "old_blog is anna_blog here",
    );
    expect(screen.getByText("One name was changed in the settings of the sites")).toBeVisible();
    expect(
      screen.getByText("anna_x is anna_y now, in a.php, b.php and 5 more files"),
    ).toBeInTheDocument();
    expect(
      screen.getByText("2 mailboxes have what is in the archive: 1,203 messages."),
    ).toBeInTheDocument();
    expect(screen.getByText(/2 messages, .* One was cut short./)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open the project anna" })).toHaveAttribute(
      "href",
      "/panel/projects/p1",
    );
    expect(screen.queryByRole("button", { name: /Leave it out/ })).not.toBeInTheDocument();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Go live" }));
    expect(await screen.findByText("It is live")).toBeInTheDocument();
    expect(live).toHaveBeenCalledTimes(1);
  });

  it("offers to try again or to give up what broke off", async () => {
    const again = vi.fn();
    const giveUp = vi.fn();
    let removed = false;
    renderHere(
      <MovePage id="m1" />,
      server(
        () => ({
          move: create(MoveSchema, {
            ...anna,
            state: MoveState.FAILED,
            problem: "The disk is full.",
            projectId: "p1",
            projectName: "anna",
            projectRemoved: removed,
          }),
        }),
        {
          again,
          giveUp: () => {
            giveUp();
            removed = true;
          },
        },
      ),
    );
    expect(await screen.findByText("The disk is full.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try it again" }));
    await waitFor(() => expect(again).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.getByRole("button", { name: "Give it up" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Give it up" }));
    expect(giveUp).not.toHaveBeenCalled();
    fireEvent.click(await screen.findByRole("button", { name: "Remove anna" }));
    await waitFor(() => expect(giveUp).toHaveBeenCalledTimes(1));
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: "Try it again" })).not.toBeInTheDocument(),
    );
  });
});
