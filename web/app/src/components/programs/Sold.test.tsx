// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  ElsewhereService,
  Level,
  ListProgramsResponseSchema,
  ProgramOfOthersSchema,
  ProgramService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { choose, renderWithApi } from "../test-utils.tsx";
import { Programs } from "./Programs.tsx";

const areas = [
  { id: "projects", name: "Projects", about: "Projects", most: Level.ALL, all: "remove projects" },
  { id: "elsewhere", name: "Sold in another program", about: "x", most: Level.ALL, all: "end it" },
  { id: "letting_in", name: "Letting customers in", about: "y", most: Level.CHANGE },
];
const whmcs = create(ProgramOfOthersSchema, {
  id: "w1",
  name: "WHMCS",
  may: [{ area: "elsewhere", level: Level.ALL }],
});
const deploy = create(ProgramOfOthersSchema, {
  id: "d1",
  name: "Deploy",
  may: [{ area: "projects", level: Level.SEE }],
});

function show() {
  const calls: object[] = [];
  let sold = [
    { projectId: "a1", projectName: "johnsshoes", number: "4711", customerName: "John Smith" },
    {
      projectId: "a2",
      projectName: "annas",
      customerName: "Anna",
      givenAt: timestampFromDate(new Date(Date.now() - 86_400_000)),
    },
  ];
  const free = [
    { id: "f1", name: "tulips", domain: "tulips.example", from: "old.example.com" },
    { id: "f2", name: "roses", domain: "roses.example", from: "old.example.com" },
    { id: "f3", name: "ours", customerName: "Somebody" },
  ];
  renderWithApi(
    <StepUpProvider>
      <Programs title="Your programs" intro="They work with it." />
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      service(ProgramService, {
        listPrograms: () =>
          create(ListProgramsResponseSchema, { areas, most: 5, programs: [whmcs, deploy] }),
        createProgram: (r) => {
          calls.push({ name: r.name, may: r.may.map((m) => [m.area, m.level]) });
          return { program: { id: "n", name: r.name }, key: "ikp_x" };
        },
      });
      service(ElsewhereService, {
        listSold: () => ({ sold, free }),
        giveProjects: (r) => {
          calls.push({ give: r.projectIds, to: r.programId });
          return { given: r.projectIds.length };
        },
        takeProject: (r) => {
          calls.push({ take: r.projectId, from: r.programId });
          sold = sold.filter((s) => s.projectId !== r.projectId);
          return {};
        },
      });
    }),
  );
  return calls;
}

describe("what a program sells", () => {
  it("ticks what WHMCS needs, and nothing else", async () => {
    const calls = show();
    fireEvent.click(await screen.findByRole("button", { name: "Make a program…" }));
    fireEvent.click(screen.getByRole("button", { name: "Tick what WHMCS needs" }));
    fireEvent.click(screen.getByRole("button", { name: "Make it, with a key" }));
    await screen.findByText("I have it");
    expect(calls).toEqual([
      {
        name: "WHMCS",
        may: [
          ["elsewhere", Level.ALL],
          ["letting_in", Level.CHANGE],
        ],
      },
    ]);
  });

  it("lists what it has, and only for a program that sells", async () => {
    show();
    fireEvent.keyDown(await screen.findByRole("button", { name: "More for Deploy" }), {
      key: "Enter",
    });
    expect(screen.queryByRole("menuitem", { name: "What it sells" })).toBeNull();
    fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });
    await choose("More for WHMCS", "What it sells");
    const list = await screen.findByRole("list", { name: "Projects of WHMCS" });
    const [first, second] = within(list).getAllByRole("listitem");
    expect(first).toHaveTextContent("johnsshoesNumber 4711 there · John Smith");
    expect(second).toHaveTextContent(/annasIt has not asked for it yet.* · Anna · Given to it on/);
  });

  it("gives it those that came from an old server", async () => {
    const calls = show();
    await choose("More for WHMCS", "What it sells");
    fireEvent.click(await screen.findByRole("button", { name: "Give it projects…: WHMCS" }));
    const form = screen.getByRole("form", { name: "Give projects to WHMCS" });
    expect(within(form).getByText("No domain yet, so it cannot be found · Somebody")).toBeVisible();
    expect(within(form).getByRole("button", { name: "Give it these" })).toBeDisabled();
    fireEvent.change(within(form).getByLabelText("Came from"), {
      target: { value: "old.example.com" },
    });
    expect(within(form).queryByLabelText("ours")).toBeNull();
    fireEvent.click(within(form).getByLabelText("All 2 that are listed"));
    fireEvent.click(within(form).getByLabelText("roses"));
    fireEvent.click(within(form).getByRole("button", { name: "Give it this one" }));
    await waitFor(() => expect(calls).toEqual([{ give: ["f1"], to: "w1" }]));
    expect(await screen.findByText("WHMCS looks after one more project.")).toBeInTheDocument();
    expect(screen.queryByRole("form")).toBeNull();
  });

  it("takes one back once somebody said so", async () => {
    const calls = show();
    await choose("More for WHMCS", "What it sells");
    fireEvent.click(await screen.findByRole("button", { name: "Take it back…: johnsshoes" }));
    expect(calls).toEqual([]);
    expect(screen.getByText(/goes on billing for it. The project stays/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Take johnsshoes back" }));
    expect(await screen.findByText("johnsshoes is yours to look after again.")).toBeInTheDocument();
    expect(calls).toEqual([{ take: "a1", from: "w1" }]);
    expect(screen.queryByText("johnsshoes")).toBeNull();
  });
});
