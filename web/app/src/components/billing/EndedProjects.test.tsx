// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  EndedWait,
  EndingService,
  type KeepEndedRequest,
  type SaveRemovalRequest,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { dayText } from "../../lib/billing.ts";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { EndedProjects } from "./EndedProjects.tsx";

const on = (y: number, m: number, d: number): Timestamp => timestampFromMs(Date.UTC(y, m - 1, d));
const ended = { endedOn: on(2027, 3, 22) };
const anna = { customerId: "c1", customerName: "Annas Bakery" };

function show({ remove = true, canManage = true, some = true } = {}) {
  const calls = { kept: [] as KeepEndedRequest[], rules: [] as SaveRemovalRequest[] };
  const transport = createRouterTransport(({ service }) => {
    service(EndingService, {
      listEnded: () => ({
        remove,
        removeDays: 30,
        projects: some
          ? [
              { projectId: "p1", name: "shop", ...anna, ...ended, removeOn: on(2027, 4, 21) },
              {
                projectId: "p2",
                name: "blog",
                ...anna,
                ...ended,
                removeOn: on(2027, 5, 11),
                saidOn: on(2027, 5, 4),
                keepUntil: on(2027, 5, 10),
              },
              { projectId: "p3", name: "bad", ...anna, ...ended, wait: EndedWait.STAFF },
              {
                projectId: "p4",
                name: "full",
                ...ended,
                wait: EndedWait.BACKUP_FAILED,
                problem: "the disk is full",
              },
              { projectId: "p5", name: "old", ...anna, ...ended },
            ]
          : [],
      }),
      keepEnded: (req) => {
        calls.kept.push(req);
        if (req.projectId === "p5") {
          throw new ConnectError("choose a day from today on", Code.InvalidArgument);
        }
        return {};
      },
      saveRemoval: (req) => {
        calls.rules.push(req);
        return {};
      },
    });
  });
  const changed = async () => {};
  return {
    calls,
    ...renderWithApi(<EndedProjects canManage={canManage} onChange={changed} />, transport),
  };
}

const project = async (name: string) => {
  const list = await screen.findByRole("list", { name: "Projects whose product has ended" });
  const found = within(list)
    .getAllByRole("listitem")
    .find((l) => within(l).queryByRole("link", { name }));
  if (!found) throw new Error(`${name} is not in the list`);
  return within(found);
};

describe("EndedProjects", () => {
  it("says of each when it is removed, or why it is not", async () => {
    const { container } = show();
    const shop = await project("shop");
    expect(shop.getByText("Its product ended on March 22, 2027.")).toBeVisible();
    expect(
      shop.getByText("It is removed on April 21, 2027. Its owners get an email a week before."),
    ).toBeVisible();
    expect(shop.queryByRole("button", { name: /^Do not keep/ })).toBeNull();
    expect(
      (await project("blog")).getByText(
        "You keep it until May 10, 2027 at least. It is removed on May 11, 2027. Its owners read of it on May 4, 2027.",
      ),
    ).toBeVisible();
    expect((await project("bad")).getByText(/suspended for something else, too/)).toBeVisible();
    expect((await project("full")).getByText(/It said: The disk is full\.$/)).toBeVisible();
    expect((await project("old")).getByText("It stays until you remove it.")).toBeVisible();
    await expectAccessible(container);
  });

  it("keeps one longer, and takes that back", async () => {
    const { calls } = show();
    const shop = await project("shop");
    fireEvent.click(shop.getByRole("button", { name: "Keep shop longer" }));
    const form = within(shop.getByRole("form", { name: "Keep shop longer" }));
    fireEvent.change(form.getByLabelText("Keep it until"), { target: { value: "" } });
    fireEvent.click(form.getByRole("button", { name: "Keep it" }));
    expect(await form.findByText("Choose a day.")).toBeVisible();
    fireEvent.change(form.getByLabelText("Keep it until"), { target: { value: "2027-06-30" } });
    fireEvent.click(form.getByRole("button", { name: "Keep it" }));
    await waitFor(() => expect(calls.kept).toHaveLength(1));
    const until = calls.kept[0]?.until;
    expect(calls.kept[0]?.projectId).toBe("p1");
    expect(until && dayText(timestampDate(until))).toBe("2027-06-30");

    const blog = await project("blog");
    fireEvent.click(blog.getByRole("button", { name: "Do not keep blog longer" }));
    await waitFor(() => expect(calls.kept).toHaveLength(2));
    expect(calls.kept[1]?.projectId).toBe("p2");
    expect(calls.kept[1]?.until).toBeUndefined();

    const old = await project("old");
    fireEvent.click(old.getByRole("button", { name: "Keep old longer" }));
    fireEvent.click(old.getByRole("button", { name: "Keep it" }));
    expect(await old.findByText(/Choose a day from today on/i)).toBeVisible();
  });

  it("removes none until the host turns that on", async () => {
    const { calls } = show({ remove: false, some: false });
    expect(await screen.findByText("None.")).toBeVisible();
    expect(screen.queryByLabelText("Days after the end")).toBeNull();
    fireEvent.click(screen.getByLabelText("Remove them after some time"));
    const days = screen.getByLabelText("Days after the end");
    expect(screen.getByText(/they count from today/)).toBeVisible();
    fireEvent.change(days, { target: { value: "6" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/^Enter a number of days from 7 to 365/)).toBeVisible();
    fireEvent.change(days, { target: { value: "60" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.rules).toHaveLength(1));
    expect(calls.rules[0]).toMatchObject({ remove: true, removeDays: 60 });
  });

  it("only shows it to those who may not change it", async () => {
    show({ canManage: false });
    await project("shop");
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.getByText("They are removed 30 days after the end.")).toBeVisible();
  });
});
