// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createRouterTransport } from "@connectrpc/connect";
import {
  type CreateInvitationRequest,
  CreateInvitationResponseSchema,
  InvitationSchema,
  ListInvitationsResponseSchema,
  RoleSchema,
  TeamService,
} from "@innkeeper/api";
import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { renderWithApi } from "../test-utils.tsx";
import { Invitations } from "./Invitations.tsx";

const roles = [
  create(RoleSchema, { id: "owner", name: "Owner", description: "Full control." }),
  create(RoleSchema, { id: "support", name: "Support", description: "Answers customers." }),
];

function server(onCreate: (req: CreateInvitationRequest) => void) {
  return createRouterTransport(({ service }) => {
    service(TeamService, {
      listInvitations: () => create(ListInvitationsResponseSchema, {}),
      createInvitation: (req) => {
        onCreate(req);
        return create(CreateInvitationResponseSchema, {
          invitation: create(InvitationSchema, { id: "i1", email: req.email, role: req.role }),
          url: "https://panel.example.com/invite#token=abc",
        });
      },
    });
  });
}

describe("Invitations", () => {
  it("invites someone and shows the link once", async () => {
    const onCreate = vi.fn();
    renderWithApi(
      <StepUpProvider>
        <Invitations roles={roles} canManage />
      </StepUpProvider>,
      server(onCreate),
    );

    expect(await screen.findByText("No pending invitations.")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Email address"), {
      target: { value: "bob@example.com" },
    });
    fireEvent.change(screen.getByLabelText("Role"), { target: { value: "owner" } });
    fireEvent.click(screen.getByRole("button", { name: "Invite" }));

    expect(await screen.findByLabelText("Invitation link")).toHaveValue(
      "https://panel.example.com/invite#token=abc",
    );
    expect(onCreate).toHaveBeenCalledWith(
      expect.objectContaining({ email: "bob@example.com", role: "owner" }),
    );
  });

  it("hides the form from people who cannot manage staff", async () => {
    renderWithApi(
      <StepUpProvider>
        <Invitations roles={roles} canManage={false} />
      </StepUpProvider>,
      server(vi.fn()),
    );
    expect(await screen.findByText("No pending invitations.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Invite" })).not.toBeInTheDocument();
  });
});
