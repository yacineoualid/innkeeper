// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  EdgeCertificateSchema,
  EdgeState,
  type ListNodesRequest,
  ListNodesResponseSchema,
  NodeEdgeSchema,
  NodeFactsSchema,
  NodeRole,
  NodeSchema,
  NodeService,
  NodeStatus,
  RemoveNodeResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { renderWithApi } from "../test-utils.tsx";
import { ServerList } from "./ServerList.tsx";

const now = timestampFromDate(new Date("2026-12-12T12:00:00Z"));

const web = create(NodeSchema, {
  id: "n1",
  name: "web-1",
  roles: [NodeRole.WEB, NodeRole.DATABASE],
  status: NodeStatus.ONLINE,
  enrolledAt: now,
  lastSeenAt: now,
  agentVersion: "0.2.0",
  address: "192.0.2.10",
  certificateExpiresAt: now,
  facts: create(NodeFactsSchema, {
    osName: "Debian GNU/Linux 13 (trixie)",
    kernel: "6.12.38",
    arch: "amd64",
    cpus: 4,
    memoryBytes: 8n * 1024n ** 3n,
    supported: true,
  }),
  edge: create(NodeEdgeSchema, {
    state: EdgeState.READY,
    hosts: 2,
    issuing: true,
    reportedAt: now,
    certificatesTotal: 1,
    certificates: [
      create(EdgeCertificateSchema, {
        host: "shop.example.com",
        issuer: "R11",
        notAfter: timestampFromDate(new Date("2099-03-01T00:00:00Z")),
      }),
    ],
  }),
});

const old = create(NodeSchema, {
  id: "n2",
  name: "old-box",
  roles: [NodeRole.DNS],
  status: NodeStatus.OFFLINE,
  enrolledAt: now,
  facts: create(NodeFactsSchema, { problems: ["cgroup v2 is not mounted"] }),
  edge: create(NodeEdgeSchema, {
    state: EdgeState.DEGRADED,
    reason: "NoContactEmail",
    message: "the edge gets no certificates until setup has a contact email for certificates",
  }),
});

function server(onList: (req: ListNodesRequest) => void, onRemove = vi.fn()) {
  return createRouterTransport(({ service }) => {
    service(NodeService, {
      listNodes: (req) => {
        onList(req);
        return create(ListNodesResponseSchema, { nodes: [web, old] });
      },
      removeNode: (req) => {
        onRemove(req.id);
        return create(RemoveNodeResponseSchema, {});
      },
    });
  });
}

function renderList(canManage: boolean, onList = vi.fn(), onRemove = vi.fn()) {
  renderWithApi(
    <StepUpProvider>
      <ServerList canManage={canManage} />
    </StepUpProvider>,
    server(onList, onRemove),
  );
}

describe("ServerList", () => {
  it("shows each server's status, roles and system", async () => {
    renderList(false);
    const list = await screen.findByRole("list", { name: "Servers" });
    const [first, second] = within(list).getAllByRole("listitem");
    if (!first || !second) throw new Error("expected two servers");
    expect(within(first).getByText("web-1")).toBeInTheDocument();
    expect(within(first).getByText("Online")).toBeInTheDocument();
    expect(within(first).getByText("Web, Database")).toBeInTheDocument();
    expect(
      within(first).getByText(
        "Debian GNU/Linux 13 (trixie) · Linux 6.12.38 · amd64 · 4 CPUs · 8.0 GiB",
      ),
    ).toBeInTheDocument();
    expect(within(first).getByText(/Agent 0\.2\.0 · From 192\.0\.2\.10/)).toBeInTheDocument();
    expect(within(second).getByText("Offline")).toBeInTheDocument();
    expect(within(second).getByText("cgroup v2 is not mounted")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Remove/ })).not.toBeInTheDocument();
  });

  it("shows each server's edge and its certificates", async () => {
    renderList(false);
    const edge = await screen.findByRole("region", { name: "Edge of web-1" });
    expect(within(edge).getByText("Ready")).toBeInTheDocument();
    expect(within(edge).getByText(/2 sites · Gets certificates · Reported/)).toBeInTheDocument();
    const table = within(edge).getByRole("table", { name: "Certificates of web-1" });
    expect(within(table).getByRole("cell", { name: "shop.example.com" })).toBeInTheDocument();
    expect(within(table).getByRole("cell", { name: "R11" })).toBeInTheDocument();

    const other = screen.getByRole("region", { name: "Edge of old-box" });
    expect(within(other).getByText("Degraded")).toBeInTheDocument();
    expect(
      within(other).getByText(
        "The edge gets no certificates until setup has a contact email for certificates.",
      ),
    ).toBeInTheDocument();
    expect(within(other).queryByRole("table")).not.toBeInTheDocument();
  });

  it("removes a server after confirmation", async () => {
    const onRemove = vi.fn();
    renderList(true, vi.fn(), onRemove);
    fireEvent.click(await screen.findByRole("button", { name: "Remove web-1" }));
    expect(screen.getByText(/will no longer be able to connect/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Keep" }));
    expect(onRemove).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "Remove web-1" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove web-1" }));
    await waitFor(() => expect(onRemove).toHaveBeenCalledWith("n1"));
  });

  it("asks for removed servers when told to", async () => {
    const onList = vi.fn();
    renderList(false, onList);
    await screen.findByRole("list", { name: "Servers" });
    expect(onList).toHaveBeenLastCalledWith(expect.objectContaining({ includeRemoved: false }));
    fireEvent.click(screen.getByLabelText("Show removed servers"));
    await waitFor(() =>
      expect(onList).toHaveBeenLastCalledWith(expect.objectContaining({ includeRemoved: true })),
    );
  });
});
