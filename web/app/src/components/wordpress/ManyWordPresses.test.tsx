// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  WordPressHoleGrade as Grade,
  WordPressHoleUse,
  WordPressHoleUser,
  WordPressService,
  WordPressTriedKind,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { ClosingHoles } from "./ClosingHoles.tsx";
import { ManyWordPresses } from "./ManyWordPresses.tsx";

const forms = {
  kind: WordPressTriedKind.PLUGIN,
  name: "forms",
  title: "Forms",
  version: "2.4",
  newVersion: "2.5",
  holes: {
    grade: Grade.NOW,
    updateCloses: true,
    holes: [
      {
        cve: "CVE-2026-1",
        grade: Grade.NOW,
        who: WordPressHoleUser.ANYONE,
        what: WordPressHoleUse.DATABASE,
      },
    ],
  },
};
const site = (id: string, more: object = {}) => ({
  siteId: id,
  site: id,
  projectId: `p-${id}`,
  project: `project-${id}`,
  version: "7.2",
  updates: 1,
  canChange: true,
  readAt: timestampFromDate(new Date("2027-01-02T02:14:00Z")),
  ...more,
});

function server() {
  const calls = { updated: [] as string[][], searched: [] as string[] };
  const waiting = new Set<string>();
  const transport = createRouterTransport(({ service }) => {
    service(WordPressService, {
      listWordPresses: (r) => {
        calls.searched.push(`${r.resellerId}:${r.search}`);
        const sites = [
          site("shop", {
            grade: Grade.NOW,
            updates: 2,
            parts: [forms],
            waits: waiting.has("shop"),
          }),
          site("blog", {
            waits: waiting.has("blog"),
            parts: r.search
              ? [{ ...forms, holes: undefined, version: "2.5", newVersion: "", off: true }]
              : [],
          }),
          site("done", { updates: 0 }),
          site("look", { canChange: false }),
        ].filter(
          (s) => r.search === "" || (r.search === "forms" && ["shop", "blog"].includes(s.site)),
        );
        return { sites, total: sites.length };
      },
      updateWordPresses: (r) => {
        calls.updated.push(r.siteIds);
        for (const id of r.siteIds) waiting.add(id);
        return {};
      },
    });
  });
  return { transport, calls };
}

describe("all WordPress sites", () => {
  it("has the worst first, and updates those that are chosen", async () => {
    const { transport, calls } = server();
    renderWithApi(<ManyWordPresses resellerId="r1" />, transport);
    const list = await screen.findByRole("list", { name: "WordPress sites" });
    const [shop, , done, look] = within(list).getAllByRole("listitem");
    expect(shop).toHaveTextContent(
      "A hole that anybody can useForms 2.4: Anybody can read the database. Version 2.5 closes it.",
    );
    expect(shop).toHaveTextContent("2 updates");
    expect(done).toHaveTextContent("Up to date");
    expect(within(done as HTMLElement).getByRole("checkbox")).toBeDisabled();
    expect(within(look as HTMLElement).getByRole("checkbox")).toBeDisabled();
    await expectAccessible();

    expect(screen.getByRole("button", { name: "Update what is chosen" })).toBeDisabled();
    fireEvent.click(screen.getByRole("checkbox", { name: "Choose all that are shown" }));
    fireEvent.click(screen.getByRole("button", { name: "Update 2 sites" }));
    expect(await screen.findByText(/^2 sites are being updated/)).toBeVisible();
    expect(calls.updated).toEqual([["shop", "blog"]]);
    expect(shop).toHaveTextContent("Waits for its turn");
    expect(calls.searched[0]).toBe("r1:");
  });

  it("finds who has a plugin, and in which version", async () => {
    const { transport, calls } = server();
    renderWithApi(<ManyWordPresses />, transport);
    fireEvent.change(await screen.findByLabelText("Search"), { target: { value: " forms " } });
    await waitFor(() => expect(calls.searched).toContain(":forms"));
    const list = screen.getByRole("list", { name: "WordPress sites" });
    await waitFor(() => expect(within(list).getAllByRole("listitem")).toHaveLength(2));
    const [shop, blog] = within(list).getAllByRole("listitem");
    expect(shop).toHaveTextContent("Forms 2.4, and 2.5 is there");
    expect(blog).toHaveTextContent("Forms 2.5, turned off");
    fireEvent.change(screen.getByLabelText("Search"), { target: { value: "nothing" } });
    expect(await screen.findByText(/^No site is like that/)).toBeVisible();
  });

  it("says so if there is none", async () => {
    const transport = createRouterTransport(({ service }) => {
      service(WordPressService, { listWordPresses: () => ({}) });
    });
    renderWithApi(<ManyWordPresses />, transport);
    expect(await screen.findByText("No WordPress sites yet")).toBeVisible();
  });
});

describe("closing holes on all sites", () => {
  const show = (list: object, canManage = true) => {
    const asked: boolean[] = [];
    const transport = createRouterTransport(({ service }) => {
      service(WordPressService, {
        getKnownHoles: () => ({ ...list, closesEverywhere: asked.at(-1) ?? false }),
        setClosingHoles: (r) => {
          asked.push(r.closesEverywhere);
          return {};
        },
      });
    });
    renderWithApi(<ClosingHoles canManage={canManage} />, transport);
    return asked;
  };
  const made = timestampFromDate(new Date("2027-01-02T12:00:00Z"));

  it("is turned on for all", async () => {
    const asked = show({ madeAt: made });
    const on = await screen.findByRole("switch");
    fireEvent.click(on);
    await waitFor(() => expect(on).toBeChecked());
    expect(asked).toEqual([true]);
    expect(screen.getByText(/By the public list of holes \(CVE\)/)).toBeVisible();
    await expectAccessible();
  });

  it("says that there is no list, or an old one", async () => {
    show({ problem: "There is no list of known holes yet" }, false);
    expect(await screen.findByText(/nobody knows of any hole/)).toBeVisible();
    expect(screen.getByRole("switch")).toBeDisabled();
    show({ madeAt: made, old: true, problem: "x could not be reached" });
    expect(await screen.findByText("The list of known holes is old")).toBeVisible();
    expect(screen.getByText(/x could not be reached\./)).toBeVisible();
  });
});
