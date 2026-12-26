// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { createRouterTransport } from "@connectrpc/connect";
import {
  ChangeMailQueueResponseSchema,
  GetMailServerResponseSchema,
  ListMailQueueResponseSchema,
  MailListState,
  MailServerService,
  MailState,
  type QueuedMessageSchema,
  SetSpamFilterResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { MailServerCard } from "./MailServerCard.tsx";

function show(
  answer: MessageInitShape<typeof GetMailServerResponseSchema> = {},
  {
    canManage = true,
    waiting = [],
  }: { canManage?: boolean; waiting?: MessageInitShape<typeof QueuedMessageSchema>[] } = {},
) {
  const did = vi.fn();
  let queue = waiting;
  let looksForSpam = true;
  const transport = createRouterTransport(({ service }) => {
    service(MailServerService, {
      getMailServer: () =>
        create(GetMailServerResponseSchema, {
          host: "host1.example.net",
          state: MailState.READY,
          looksForSpam,
          learnedSpam: 12n,
          learnedGood: 3n,
          learnedEnough: 200,
          ...answer,
        }),
      setSpamFilter: (req) => {
        did(req.nodeId, req.on);
        looksForSpam = req.on;
        return create(SetSpamFilterResponseSchema, {});
      },
      listMailQueue: () =>
        create(ListMailQueueResponseSchema, { messages: queue, count: queue.length }),
      changeMailQueue: (req) => {
        did(req.delete ? "delete" : "try", req.ids);
        if (req.delete) queue = queue.filter((m) => !req.ids.includes(m.id ?? ""));
        return create(ChangeMailQueueResponseSchema, {});
      },
    });
  });
  return { ...renderWithApi(<MailServerCard nodeId="n1" canManage={canManage} />, transport), did };
}

describe("MailServerCard", () => {
  it("turns the look for spam off and on", async () => {
    const { did, container } = show();
    expect(await screen.findByText(/Others bring mail to host1.example.net/)).toBeVisible();
    expect(screen.getByText(/It learned from 12 spam and 3 good messages/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Stop looking for spam" }));
    fireEvent.click(await screen.findByRole("button", { name: "Look for spam" }));
    await waitFor(() =>
      expect(did.mock.calls).toEqual([
        ["n1", false],
        ["n1", true],
      ]),
    );
    expect(await screen.findByRole("button", { name: "Stop looking for spam" })).toBeVisible();
  });

  it("says what is wrong, and that no domain has mail yet", async () => {
    show({ message: "The spam filter is being set up." }, { canManage: false });
    expect(await screen.findByText("The spam filter is being set up.")).toBeVisible();
    expect(screen.queryByRole("button", { name: /looking for spam/ })).toBeNull();
    expect(await screen.findByText(/Nothing waits/)).toBeVisible();
    show({ state: MailState.UNSPECIFIED });
    expect(
      await screen.findByText(/No project on this server has a domain with mail/),
    ).toBeVisible();
  });

  it("shows what waits, tries it again and deletes it", async () => {
    const waiting = [
      { id: "A1", from: "a@example.com", to: ["x@far.example"], why: "Connection timed out" },
      { id: "B2", from: "", to: ["y@far.example"] },
      { id: "C3", from: "c@example.com", to: ["z@far.example"], held: true },
    ];
    const { did, container } = show({}, { waiting });
    expect(await screen.findByText(/Connection timed out/)).toBeVisible();
    expect(screen.getByText("Held back")).toBeVisible();
    await expectAccessible(container);
    const press = async (name: string) =>
      fireEvent.click(await screen.findByRole("button", { name }));
    await press("Try all now");
    await waitFor(() => expect(did).toHaveBeenLastCalledWith("try", ["A1", "B2"]));
    await press("Try the message from a@example.com to x@far.example now");
    await waitFor(() => expect(did).toHaveBeenLastCalledWith("try", ["A1"]));
    expect(screen.queryByRole("button", { name: /^Try the message from c@/ })).toBeNull();
    await press("Delete the message from c@example.com to z@far.example");
    await waitFor(() => expect(screen.queryByText("Held back")).toBeNull());
    expect(did).toHaveBeenLastCalledWith("delete", ["C3"]);
  });

  it("says whether the server is on a list of senders of spam", async () => {
    const list = { address: "203.0.113.5", link: "https://check.example/" };
    const { container } = show({
      lists: [
        { ...list, name: "Spamhaus", state: MailListState.LISTED },
        { ...list, name: "SpamCop", state: MailListState.CLEAN },
        { ...list, name: "PSBL", state: MailListState.SILENT },
      ],
    });
    expect(await screen.findByText("On the list")).toBeVisible();
    expect(screen.getByText("Not on it")).toBeVisible();
    expect(screen.getByText("It does not answer")).toBeVisible();
    expect(screen.getAllByRole("link")).toHaveLength(1);
    expect(screen.getByText(/Lists do not answer everybody/)).toBeVisible();
    await expectAccessible(container);
  });

  it("only shows what waits to those who may not change it", async () => {
    show(
      {},
      { canManage: false, waiting: [{ id: "A1", from: "a@example.com", to: ["x@far.example"] }] },
    );
    expect(await screen.findByRole("list", { name: "Messages that wait" })).toBeVisible();
    expect(screen.getAllByRole("button").map((b) => b.textContent)).toEqual(["Look again"]);
  });

  it("is not there on a server that can have no mail", async () => {
    const { container } = show({ host: "", why: "it lacks a role" });
    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });
});
