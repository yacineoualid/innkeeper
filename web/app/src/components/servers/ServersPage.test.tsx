// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  type JoinTokenSchema,
  ListJoinTokensResponseSchema,
  ListNeedsResponseSchema,
  ListNodesResponseSchema,
  ListServerLoadsResponseSchema,
  MonitorService,
  NeedService,
  NeedUrgency,
  NodeRole,
  type NodeSchema,
  NodeService,
  NodeStatus,
  OpenNeedKind,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { ServersPage } from "./ServersPage.tsx";

const now = timestampFromDate(new Date("2026-12-12T12:00:00Z"));
const GiB = 1024n ** 3n;

const nodes = (): MessageInitShape<typeof NodeSchema>[] => [
  {
    id: "n1",
    name: "web-1",
    roles: [NodeRole.CONTROL, NodeRole.EDGE, NodeRole.WEB, NodeRole.DATABASE],
    status: NodeStatus.ONLINE,
    enrolledAt: now,
    lastSeenAt: now,
    facts: { osName: "Ubuntu 24.04.4 LTS", cpus: 4, memoryBytes: 8n * GiB, supported: true },
  },
  {
    id: "n2",
    name: "old-box",
    roles: [NodeRole.DNS],
    status: NodeStatus.OFFLINE,
    enrolledAt: now,
    facts: { problems: ["cgroup v2 is not mounted"] },
  },
  { id: "n3", name: "gone-1", roles: [NodeRole.WEB], status: NodeStatus.REMOVED, removedAt: now },
];

function show({
  canManage = true,
  tokens = [],
  onCancel = vi.fn(),
  servers = nodes(),
}: {
  canManage?: boolean;
  tokens?: MessageInitShape<typeof JoinTokenSchema>[];
  onCancel?: (id: string) => void;
  servers?: MessageInitShape<typeof NodeSchema>[];
} = {}) {
  let open = tokens;
  return renderWithApi(
    <StepUpProvider>
      <ServersPage canManage={canManage} />
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      signedIn(service, { role: "owner", permissions: ["nodes.read", "nodes.manage"] });
      service(NodeService, {
        listNodes: () => create(ListNodesResponseSchema, { nodes: servers }),
        listJoinTokens: () => create(ListJoinTokensResponseSchema, { joinTokens: open }),
        cancelJoinToken: (r) => {
          onCancel(r.id);
          open = [];
          return {};
        },
      });
      service(MonitorService, {
        listServerLoads: () =>
          create(ListServerLoadsResponseSchema, {
            servers: servers.map((n) => ({
              nodeId: n.id,
              projects: 3,
              sites: 12,
              cpu: 0.31,
              state: {
                memoryUsed: 2n * GiB,
                memoryTotal: 8n * GiB,
                disks: [
                  { path: "/", sizeBytes: 100n * GiB, usedBytes: 20n * GiB },
                  { path: "/srv", sizeBytes: 100n * GiB, usedBytes: 88n * GiB },
                ],
              },
            })),
          }),
      });
      service(NeedService, {
        listNeeds: () =>
          create(ListNeedsResponseSchema, {
            needs: [
              {
                id: "disk",
                kind: OpenNeedKind.DISK,
                urgency: NeedUrgency.SOON,
                title: "web-1 fills up",
                action: "What helps",
                link: "/console/servers/n1/disk?path=%2Fsrv",
                count: 1,
              },
              {
                id: "ticket",
                kind: OpenNeedKind.TICKET,
                urgency: NeedUrgency.NOW,
                title: "Somebody waits for an answer",
                action: "Answer",
                link: "/console/support",
                count: 1,
              },
            ],
          }),
      });
    }),
  );
}

it("has a line for each server, and lights up what is wrong with one", async () => {
  const { container } = show();
  const table = await screen.findByRole("table", { name: "Servers" });
  const [, first, second, ...more] = within(table).getAllByRole("row");
  if (!first || !second) throw new Error("expected two servers");
  expect(more).toHaveLength(0);
  expect(within(first).getByRole("link", { name: "web-1" })).toHaveAttribute(
    "href",
    "/console/servers/n1",
  );
  expect(first).toHaveTextContent("The panel, websites and databases");
  await waitFor(() => expect(first).toHaveTextContent("31%"));
  expect(within(first).getByRole("meter", { name: "Memory of web-1:" })).toHaveAttribute(
    "aria-valuetext",
    "2.0 GiB of 8.0 GiB",
  );
  // Of several disks, the fullest one says how it is.
  expect(within(first).getByRole("meter", { name: "Disk /srv of web-1:" })).toHaveAttribute(
    "aria-valuetext",
    "88.0 GiB of 100 GiB",
  );
  expect(first).toHaveTextContent("Ubuntu 24.04.4");
  // What one that is away said last says nothing of now.
  expect(within(second).getByText("Does not answer")).toBeVisible();
  expect(within(second).queryByRole("meter")).toBeNull();
  expect(
    screen.getByText("One of two does not answer. web-1 needs a look.", { exact: false }),
  ).toBeVisible();
  // Only what is about servers is lit here.
  const lamp = screen.getByRole("region", { name: "Needs you" });
  expect(within(lamp).getAllByRole("listitem")).toHaveLength(1);
  expect(within(lamp).getByText("web-1 fills up")).toBeVisible();
  await expectAccessible(container);
});

it("shows those that were removed when somebody asks for them", async () => {
  show();
  await screen.findByRole("table", { name: "Servers" });
  expect(screen.queryByText("gone-1")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Show the one that was removed" }));
  expect(screen.getByRole("link", { name: "gone-1" })).toBeVisible();
  expect(screen.getByText("Removed")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Hide the one that was removed" }));
  expect(screen.queryByText("gone-1")).toBeNull();
});

it("says which ones are awaited, and takes the command for one back", async () => {
  const onCancel = vi.fn();
  show({
    onCancel,
    tokens: [
      {
        id: "t1",
        roles: [NodeRole.MAIL_MX],
        createdAt: now,
        expiresAt: now,
        createdByName: "Olive Owner",
      },
    ],
  });
  const list = await screen.findByRole("list", { name: "Servers that are awaited" });
  expect(list).toHaveTextContent(/Mail\. Its command works until .* and is from Olive Owner\./);
  fireEvent.click(within(list).getByRole("button", { name: /^Take it back/ }));
  await waitFor(() => expect(onCancel).toHaveBeenCalledWith("t1"));
  await waitFor(() =>
    expect(screen.queryByRole("list", { name: "Servers that are awaited" })).toBeNull(),
  );
});

it("lets nobody change anything who may only look", async () => {
  show({ canManage: false, tokens: [{ id: "t1", roles: [NodeRole.WEB] }] });
  await screen.findByRole("list", { name: "Servers that are awaited" });
  expect(screen.queryByRole("button", { name: "Add a server" })).toBeNull();
  expect(screen.queryByRole("button", { name: /^Take it back/ })).toBeNull();
});

it("says what to do while there is none", async () => {
  show({ servers: [] });
  expect(await screen.findByText("No servers yet")).toBeVisible();
  expect(screen.getByText(/It takes a command on the new server/)).toBeVisible();
});
