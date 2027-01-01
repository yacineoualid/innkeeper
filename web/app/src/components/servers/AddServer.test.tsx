// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { createRouterTransport } from "@connectrpc/connect";
import {
  type CreateJoinTokenRequest,
  CreateJoinTokenResponseSchema,
  GetVersionResponseSchema,
  ListNodesResponseSchema,
  NodeRole,
  NodeSchema,
  NodeService,
  NodeStatus,
  SystemService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { AddServer } from "./AddServer.tsx";

const first = create(NodeSchema, { id: "n1", name: "web-1", status: NodeStatus.ONLINE });

function show(version = "v0.4.0") {
  const onCreate = vi.fn((_: CreateJoinTokenRequest) => {});
  const nodes: MessageInitShape<typeof NodeSchema>[] = [{ ...first }];
  renderWithApi(
    <StepUpProvider>
      <AddServer here={[first]} onClose={vi.fn()} onCreated={vi.fn()} />
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      service(SystemService, {
        getVersion: () => create(GetVersionResponseSchema, { version }),
      });
      service(NodeService, {
        listNodes: () => create(ListNodesResponseSchema, { nodes }),
        createJoinToken: (r) => {
          onCreate(r);
          return create(CreateJoinTokenResponseSchema, { token: "ikjoin_abc" });
        },
      });
    }),
  );
  return { onCreate, nodes };
}

it("asks what it is for, shows the command, and says when it is there", async () => {
  const { onCreate, nodes } = show();
  const dialog = await screen.findByRole("dialog", { name: "Add a server" });
  expect(screen.getByRole("radio", { name: /^Websites/ })).toBeChecked();
  await expectAccessible(dialog);
  fireEvent.click(screen.getByRole("button", { name: "Show the command" }));
  expect(await screen.findByLabelText("Join command")).toHaveValue(
    "curl -fsSLO https://github.com/yacineoualid/innkeeper/releases/download/v0.4.0/install.sh && sudo bash install.sh --join ikjoin_abc",
  );
  expect(screen.getByLabelText("Command for the agent")).toHaveValue(
    "sudo innkeeperd join ikjoin_abc",
  );
  // All that projects need, so that they can go there.
  expect(onCreate.mock.calls[0]?.[0].roles).toEqual([
    NodeRole.EDGE,
    NodeRole.WEB,
    NodeRole.DATABASE,
    NodeRole.MAIL_MX,
    NodeRole.MAIL_STORE,
    NodeRole.MAIL_OUT,
  ]);
  expect(screen.getByText("It has not called yet")).toBeVisible();
  await expectAccessible(dialog);
  nodes.push({
    id: "n2",
    name: "web-2",
    roles: [NodeRole.WEB],
    status: NodeStatus.ONLINE,
  });
  expect(await screen.findByText("web-2 is there", undefined, { timeout: 5_000 })).toBeVisible();
  expect(screen.getByRole("link", { name: "Look at web-2" })).toHaveAttribute(
    "href",
    "/console/servers/n2",
  );
});

it("has one be a name server, or chooses each of its jobs", async () => {
  const { onCreate } = show("dev");
  fireEvent.click(await screen.findByRole("radio", { name: /^Choose each job/ }));
  fireEvent.click(screen.getByRole("checkbox", { name: /^Web/ }));
  expect(screen.getByText("Choose at least one of them.")).toBeVisible();
  expect(screen.getByRole("button", { name: "Show the command" })).toBeDisabled();
  fireEvent.click(screen.getByRole("checkbox", { name: /^Backup/ }));
  fireEvent.click(screen.getByRole("radio", { name: /^A second name server/ }));
  fireEvent.click(screen.getByRole("button", { name: "Show the command" }));
  await waitFor(() => expect(onCreate).toHaveBeenCalled());
  expect(onCreate.mock.calls[0]?.[0].roles).toEqual([NodeRole.DNS]);
  // Of a version that nobody gave out, there is no installer to load.
  expect(await screen.findByLabelText("Join command")).toHaveValue(
    "sudo innkeeperd join ikjoin_abc",
  );
  expect(screen.queryByText("If it has the agent already")).toBeNull();
});
