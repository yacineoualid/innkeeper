// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createRouterTransport } from "@connectrpc/connect";
import {
  GetCurrentUserResponseSchema,
  GetInstallationResponseSchema,
  HostingService,
  NodeRole,
  NodeService,
  PlanService,
  SetupService,
  TeamService,
} from "@innkeeper/api";
import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { renderWithApi } from "../test-utils.tsx";
import { Checklist } from "./Checklist.tsx";

const api = (features: string[] = []) =>
  createRouterTransport(({ service }) => {
    service(SetupService, {
      getInstallation: () =>
        create(GetInstallationResponseSchema, { setupFinished: true, features }),
    });
    service(NodeService, { listNodes: () => ({ nodes: [{ id: "n1", roles: [NodeRole.WEB] }] }) });
    service(HostingService, { listAccounts: () => ({ accounts: [] }) });
    service(PlanService, { listPlans: () => ({ plans: [] }) });
    service(TeamService, {
      listMembers: () => ({ members: [{ role: "owner" }] }),
      listInvitations: () => ({ invitations: [] }),
    });
  });

const me = (permissions: string[]) => create(GetCurrentUserResponseSchema, { permissions });

describe("Checklist", () => {
  it("ticks what is done, for the items the role can see", async () => {
    renderWithApi(<Checklist me={me(["nodes.read", "hosting.read"])} host="localhost" />, api());
    expect(await screen.findByText(/^Done\. This server/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Make a project" })).toHaveAttribute("href", "/panel");
    expect(screen.queryByRole("link", { name: "Invite your team" })).toBeNull();
    expect(screen.queryByRole("link", { name: /domain/ })).toBeNull();
  });

  it("speaks of hosting accounts where customers have them", async () => {
    renderWithApi(<Checklist me={me(["hosting.read"])} host="x.test" />, api(["customers"]));
    expect(
      await screen.findByRole("link", { name: "Create a hosting account" }),
    ).toBeInTheDocument();
  });

  it("has plans where there are customers", async () => {
    const both = me(["hosting.read", "plans.read"]);
    const { unmount } = renderWithApi(<Checklist me={both} host="x.test" />, api(["customers"]));
    expect(await screen.findByRole("link", { name: "Make your plans" })).toHaveAttribute(
      "href",
      "/console/plans",
    );
    unmount();
    renderWithApi(<Checklist me={both} host="x.test" />, api());
    expect(await screen.findByRole("link", { name: "Make a project" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Make your plans" })).toBeNull();
  });

  it.each([
    ["panel.example.com", "Done. It is at panel.example.com."],
    ["panel.203-0-113-5.sslip.io", /is a name of a free service/],
    ["localhost", /through an SSH tunnel/],
  ])("says whether the panel has a domain of its own: %s", async (host, text) => {
    renderWithApi(<Checklist me={me(["settings.read"])} host={host} />, api());
    expect(await screen.findByText(text)).toBeInTheDocument();
  });

  it("says when the role has nothing to set up", async () => {
    renderWithApi(<Checklist me={me([])} host="localhost" />, api());
    expect(await screen.findByText("Your role has nothing to set up here.")).toBeInTheDocument();
  });
});
