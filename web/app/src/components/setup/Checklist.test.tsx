// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createRouterTransport } from "@connectrpc/connect";
import {
  GetCurrentUserResponseSchema,
  HostingService,
  NodeRole,
  NodeService,
  TeamService,
} from "@innkeeper/api";
import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { renderWithApi } from "../test-utils.tsx";
import { Checklist } from "./Checklist.tsx";

const api = createRouterTransport(({ service }) => {
  service(NodeService, { listNodes: () => ({ nodes: [{ id: "n1", roles: [NodeRole.WEB] }] }) });
  service(HostingService, { listAccounts: () => ({ accounts: [] }) });
  service(TeamService, {
    listMembers: () => ({ members: [{ role: "owner" }] }),
    listInvitations: () => ({ invitations: [] }),
  });
});

const me = (permissions: string[]) => create(GetCurrentUserResponseSchema, { permissions });

describe("Checklist", () => {
  it("ticks what is done, for the items the role can see", async () => {
    renderWithApi(<Checklist me={me(["nodes.read", "hosting.read"])} />, api);
    expect(await screen.findByText(/^Done\. This server/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Create a hosting account" })).toBeInTheDocument();
    expect(screen.getByText(/^A Linux user/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Invite your team" })).toBeNull();
  });

  it("says when the role has nothing to set up", async () => {
    renderWithApi(<Checklist me={me([])} />, api);
    expect(await screen.findByText("Your role has nothing to set up here.")).toBeInTheDocument();
  });
});
