// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  CancelJoinTokenResponseSchema,
  type CreateJoinTokenRequest,
  CreateJoinTokenResponseSchema,
  JoinTokenSchema,
  ListJoinTokensResponseSchema,
  NodeRole,
  NodeService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { renderWithApi } from "../test-utils.tsx";
import { JoinTokens } from "./JoinTokens.tsx";

const now = timestampFromDate(new Date("2026-12-12T12:00:00Z"));
const open = create(JoinTokenSchema, {
  id: "t1",
  roles: [NodeRole.MAIL_MX],
  createdAt: now,
  expiresAt: now,
  createdByName: "Olive Owner",
});

function server(onCreate: (req: CreateJoinTokenRequest) => void, onCancel = vi.fn()) {
  return createRouterTransport(({ service }) => {
    service(NodeService, {
      listJoinTokens: () => create(ListJoinTokensResponseSchema, { joinTokens: [open] }),
      createJoinToken: (req) => {
        onCreate(req);
        return create(CreateJoinTokenResponseSchema, {
          joinToken: create(JoinTokenSchema, { id: "t2", roles: req.roles }),
          token: "ikjoin_abc",
        });
      },
      cancelJoinToken: (req) => {
        onCancel(req.id);
        return create(CancelJoinTokenResponseSchema, {});
      },
    });
  });
}

function renderTokens(canManage: boolean, onCreate = vi.fn(), onCancel = vi.fn()) {
  renderWithApi(
    <StepUpProvider>
      <JoinTokens canManage={canManage} />
    </StepUpProvider>,
    server(onCreate, onCancel),
  );
}

describe("JoinTokens", () => {
  it("creates a token for the chosen roles and shows the command once", async () => {
    const onCreate = vi.fn();
    renderTokens(true, onCreate);
    expect(await screen.findByLabelText("Web")).toBeChecked();
    fireEvent.click(screen.getByLabelText("Database"));
    fireEvent.click(screen.getByRole("button", { name: "Create join token" }));

    expect(await screen.findByLabelText("Join command")).toHaveValue(
      "sudo innkeeperd join ikjoin_abc",
    );
    expect(onCreate).toHaveBeenCalledWith(
      expect.objectContaining({ roles: [NodeRole.WEB, NodeRole.DATABASE] }),
    );
  });

  it("needs at least one role", async () => {
    renderTokens(true);
    fireEvent.click(await screen.findByLabelText("Web"));
    expect(screen.getByRole("button", { name: "Create join token" })).toBeDisabled();
    expect(screen.getByText("Choose at least one role.")).toBeInTheDocument();
  });

  it("lists open tokens and cancels one", async () => {
    const onCancel = vi.fn();
    renderTokens(true, vi.fn(), onCancel);
    const list = await screen.findByRole("list", { name: "Open join tokens" });
    expect(within(list).getByText("Mail in")).toBeInTheDocument();
    expect(within(list).getByText(/Created by Olive Owner/)).toBeInTheDocument();
    fireEvent.click(within(list).getByRole("button", { name: /Cancel the join token/ }));
    await waitFor(() => expect(onCancel).toHaveBeenCalledWith("t1"));
  });

  it("shows readers the tokens without the form", async () => {
    renderTokens(false);
    const list = await screen.findByRole("list", { name: "Open join tokens" });
    expect(within(list).queryByRole("button")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Create join token" })).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Join tokens" })).toBeInTheDocument();
  });
});
