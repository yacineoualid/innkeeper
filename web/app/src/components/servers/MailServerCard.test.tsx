// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { createRouterTransport } from "@connectrpc/connect";
import {
  GetMailServerResponseSchema,
  MailServerService,
  MailState,
  SetSpamFilterResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { MailServerCard } from "./MailServerCard.tsx";

function show(
  answer: MessageInitShape<typeof GetMailServerResponseSchema> = {},
  { canManage = true } = {},
) {
  const did = vi.fn();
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
    expect(screen.queryByRole("button")).toBeNull();
    show({ state: MailState.UNSPECIFIED });
    expect(
      await screen.findByText(/No project on this server has a domain with mail/),
    ).toBeVisible();
  });

  it("is not there on a server that can have no mail", async () => {
    const { container } = show({ host: "", why: "it lacks a role" });
    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });
});
