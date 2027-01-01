// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AlertKind,
  EdgeState,
  FirewallService,
  FirewallState,
  GetFirewallResponseSchema,
  GetQuotasResponseSchema,
  GetServerMetricsResponseSchema,
  ListAlertsResponseSchema,
  ListNeedsResponseSchema,
  ListNodesResponseSchema,
  ListServerLoadsResponseSchema,
  MonitorService,
  NeedService,
  NodeRole,
  NodeSchema,
  NodeService,
  NodeStatus,
  QuotaService,
  QuotaState,
  ServerService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { ServerPage, type ServerPart } from "./ServerPage.tsx";

const at = timestampFromDate(new Date("2026-12-12T12:00:00Z"));
const GiB = 1024n ** 3n;

const server: MessageInitShape<typeof NodeSchema> = {
  id: "n1",
  name: "web-1",
  roles: [NodeRole.EDGE, NodeRole.WEB, NodeRole.DATABASE],
  status: NodeStatus.ONLINE,
  enrolledAt: at,
  lastSeenAt: at,
  agentVersion: "0.4.0",
  address: "192.0.2.10",
  certificateExpiresAt: at,
  facts: {
    osName: "Ubuntu 24.04.4 LTS",
    kernel: "6.8.0",
    arch: "amd64",
    cpus: 4,
    memoryBytes: 8n * GiB,
    sshPort: 22,
    addresses: ["192.0.2.10", "10.0.0.2"],
  },
  edge: {
    state: EdgeState.READY,
    hosts: 2,
    issuing: true,
    certificatesTotal: 120,
    certificates: [
      {
        host: "shop.example.com",
        issuer: "R11",
        notAfter: timestampFromDate(new Date("2099-03-01T00:00:00Z")),
      },
    ],
  },
};

function show(
  part: ServerPart,
  {
    node = {},
    running = true,
    needs = [],
    canManage = true,
  }: {
    node?: MessageInitShape<typeof NodeSchema>;
    running?: boolean;
    needs?: { id: string; title: string; link: string }[];
    canManage?: boolean;
  } = {},
) {
  const did = { remove: vi.fn(), restart: vi.fn() };
  const view = renderWithApi(
    <StepUpProvider>
      <ServerPage id="n1" part={part} canManage={canManage} />
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      signedIn(service, { role: "owner", permissions: ["nodes.read", "nodes.manage"] });
      service(NodeService, {
        listNodes: () =>
          create(ListNodesResponseSchema, {
            nodes: [
              create(NodeSchema, { ...server, ...node } as MessageInitShape<typeof NodeSchema>),
            ],
          }),
        removeNode: (r) => {
          did.remove(r.id);
          return {};
        },
        restartNode: (r) => {
          did.restart(r.id);
          return {};
        },
      });
      service(NeedService, {
        listNeeds: () =>
          create(ListNeedsResponseSchema, {
            needs: needs.map((n) => ({ ...n, action: "Look at it", count: 1 })),
          }),
      });
      service(QuotaService, {
        getQuotas: () => create(GetQuotasResponseSchema, { state: QuotaState.ON, boot: "one" }),
      });
      service(FirewallService, {
        getFirewall: () => create(GetFirewallResponseSchema, { state: FirewallState.OFF }),
      });
      service(MonitorService, {
        listAlerts: () =>
          create(ListAlertsResponseSchema, {
            alerts: [
              { id: "a", nodeId: "n1", kind: AlertKind.DISK, summary: "The disk fills up." },
              {
                id: "b",
                nodeId: "n1",
                accountId: "p1",
                kind: AlertKind.SITE,
                summary: "shop.example.com answers with an error.",
                beganAt: at,
              },
            ],
          }),
        listServerLoads: () =>
          create(ListServerLoadsResponseSchema, { servers: [{ nodeId: "n1", projects: 2 }] }),
        getServerMetrics: () =>
          create(GetServerMetricsResponseSchema, {
            latest: {
              at,
              memoryUsed: GiB,
              memoryTotal: 8n * GiB,
              services: [
                { service: ServerService.EDGE, running: true },
                { service: ServerService.MARIADB, running },
              ],
            },
          }),
      });
    }),
  );
  return { ...view, did };
}

it("says how a server does, what runs, and what it is", async () => {
  const { container } = show("how");
  expect(await screen.findByRole("heading", { level: 1, name: "web-1" })).toBeVisible();
  expect(
    screen.getByText("Websites and databases. 4 processors and 8.0 GiB of memory."),
  ).toBeVisible();
  const tabs = screen.getByRole("navigation", { name: "Sections of web-1" });
  expect(
    within(tabs)
      .getAllByRole("link")
      .map((a) => [a.textContent, a.getAttribute("href"), a.getAttribute("aria-current")]),
  ).toEqual([
    ["How it does", "/console/servers/n1", "page"],
    ["What it does", "/console/servers/n1/work", null],
    ["Who gets in", "/console/servers/n1/ports", null],
  ]);
  // What is about one of its sites stands here; what is about itself is lit on the page.
  expect(await screen.findByText(/^shop.example.com answers with an error/)).toBeVisible();
  expect(screen.queryByText(/^The disk fills up/)).toBeNull();
  expect(await screen.findByText("All two run")).toBeVisible();
  expect(screen.getByText("192.0.2.10, 10.0.0.2")).toBeVisible();
  expect(screen.getByText("Ubuntu 24.04.4 LTS, Linux 6.8.0, amd64")).toBeVisible();
  await expectAccessible(container);
});

it("says which service does not run", async () => {
  show("how", { running: false });
  expect(await screen.findByText("One of them does not run")).toBeVisible();
  expect(screen.getByRole("list", { name: "Services" })).toHaveTextContent("MariaDB does not run");
});

it("has what was set up once in sentences, and its certificates in a window", async () => {
  const { container } = show("what");
  const rules = await screen.findByRole("list", { name: "What it does" });
  expect(await within(rules).findByText("It answers for 2 addresses")).toBeVisible();
  expect(await within(rules).findByText("No project takes more than it may")).toBeVisible();
  await expectAccessible(container);
  fireEvent.click(within(rules).getByRole("button", { name: "Certificates…" }));
  const dialog = await screen.findByRole("dialog", { name: "Certificates" });
  expect(dialog).toHaveTextContent("The 1 that run out first, of 120.");
  expect(within(dialog).getByRole("cell", { name: "shop.example.com" })).toBeVisible();
  await expectAccessible(dialog);
});

it("says what is wrong with its edge", async () => {
  show("what", {
    node: {
      edge: {
        state: EdgeState.DEGRADED,
        message: "the edge gets no certificates until setup has a contact email",
      },
    },
  });
  expect(
    await screen.findByText("The edge gets no certificates until setup has a contact email."),
  ).toBeVisible();
  expect(screen.queryByRole("button", { name: "Certificates…" })).toBeNull();
});

it("takes a server out once somebody has read what comes of it", async () => {
  const { did } = show("what");
  fireEvent.click(await screen.findByRole("button", { name: "Take it out…" }));
  const dialog = await screen.findByRole("dialog", { name: "Take out web-1" });
  await waitFor(() => expect(dialog).toHaveTextContent("2 projects are on it."));
  await expectAccessible(dialog);
  fireEvent.click(within(dialog).getByRole("button", { name: "Keep it" }));
  expect(did.remove).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Take it out…" }));
  fireEvent.click(await screen.findByRole("button", { name: "Take it out" }));
  await waitFor(() => expect(did.remove).toHaveBeenCalledWith("n1"));
});

it("keeps the one that the panel is on", async () => {
  show("what", { node: { roles: [NodeRole.CONTROL, NodeRole.WEB] } });
  expect(await screen.findByText("It is the main server, and stays")).toBeVisible();
  expect(screen.queryByRole("button", { name: "Take it out…" })).toBeNull();
});

it("restarts it where the lamp says that it waits for that", async () => {
  const { did } = show("how", {
    needs: [
      {
        id: "advice:restart:n1",
        title: "web-1 waits for a restart",
        link: "/console/servers/n1",
      },
      { id: "x", title: "A disk of web-1 fills up", link: "/console/servers/n1" },
      { id: "y", title: "Another one waits", link: "/console/servers/n2" },
    ],
  });
  const lamp = await screen.findByRole("region", { name: "Needs you" });
  expect(within(lamp).getAllByRole("listitem")).toHaveLength(2);
  // A way to this very page would lead nowhere.
  expect(within(lamp).queryByRole("link")).toBeNull();
  fireEvent.click(within(lamp).getByRole("button", { name: "Restart it…" }));
  fireEvent.click(await screen.findByRole("button", { name: "Restart it now" }));
  await waitFor(() => expect(did.restart).toHaveBeenCalledWith("n1"));
  expect(await screen.findByText("The server restarts")).toBeVisible();
});

it("has only the past of one that was removed", async () => {
  show("who", { node: { status: NodeStatus.REMOVED, removedAt: at } });
  expect(await screen.findByText("Removed", { selector: "span" })).toBeVisible();
  expect(screen.queryByRole("navigation")).toBeNull();
  expect(screen.queryByRole("button", { name: /More/ })).toBeNull();
  expect(await screen.findByText("Last heard from")).toBeVisible();
});

it("shows who gets in", async () => {
  show("who", { canManage: false });
  expect(await screen.findByText("It is off")).toBeVisible();
  expect(screen.queryByRole("button")).toBeNull();
});
