// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  GetQuotasResponseSchema,
  NodeService,
  QuotaService,
  QuotaState,
  type RestartNodeRequest,
  type SetQuotasRequest,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { QuotaCard } from "./Quota.tsx";

type Answer = MessageInitShape<typeof GetQuotasResponseSchema>;

function setup(first: Answer, { canManage = true } = {}) {
  const server = { says: first, away: false, run: 1 };
  const setQuotas = vi.fn((r: SetQuotasRequest) => {
    server.says = {
      state: r.on ? QuotaState.RESTART_TO_TURN_ON : QuotaState.OFF,
    };
    return {};
  });
  const restartNode = vi.fn((_: RestartNodeRequest) => {
    server.away = true;
    return {};
  });
  const transport = createRouterTransport(({ service }) => {
    service(QuotaService, {
      getQuotas: () => {
        if (server.away) throw new ConnectError("no answer", Code.Unavailable);
        return create(GetQuotasResponseSchema, {
          fileSystem: "ext4",
          mount: "/",
          boot: `run ${server.run}`,
          ...server.says,
        });
      },
      setQuotas,
    });
    service(NodeService, { restartNode });
  });
  const view = renderWithApi(
    <StepUpProvider>
      <QuotaCard nodeId="n1" canManage={canManage} />
    </StepUpProvider>,
    transport,
  );
  return { ...view, server, setQuotas, restartNode };
}

describe("QuotaCard", () => {
  it("turns disk limits on, with a restart", async () => {
    const { container, server, setQuotas, restartNode } = setup({ state: QuotaState.OFF });
    fireEvent.click(await screen.findByRole("button", { name: "Turn disk limits on" }));
    await waitFor(() => expect(setQuotas).toHaveBeenCalled());
    expect(setQuotas.mock.calls[0]?.[0]).toMatchObject({ nodeId: "n1", on: true });
    fireEvent.click(await screen.findByRole("button", { name: "Restart the server…" }));
    const dialog = await screen.findByRole("dialog", { name: "Restart the server" });
    expect(dialog).toHaveTextContent(/sites and apps are away/);
    await expectAccessible(dialog);
    expect(restartNode).not.toHaveBeenCalled();
    fireEvent.click(within(dialog).getByRole("button", { name: "Restart it now" }));
    expect(await screen.findByRole("status")).toHaveTextContent(/^The server restarts/);
    expect(restartNode.mock.calls[0]?.[0]).toMatchObject({ id: "n1" });
    expect(screen.queryByRole("button")).toBeNull();

    server.says = { state: QuotaState.ON };
    server.run = 2;
    server.away = false;
    expect(
      await screen.findByText(/^The kernel holds each project/, undefined, { timeout: 5_000 }),
    ).toHaveTextContent("on the ext4 file system at /.");
    await expectAccessible(container);
    expect(screen.getByRole("button", { name: "Turn disk limits off" })).toBeVisible();
  });

  it("says when a restart did not help", async () => {
    setup({
      state: QuotaState.RESTART_TO_TURN_ON,
      lastStart: "The kernel that started cannot do quotas.",
      kernelsWithout: ["6.8.0-155-generic"],
    });
    expect(await screen.findByText("The kernel that started cannot do quotas.")).toBeVisible();
    expect(screen.getByText(/cannot limit disk/)).toHaveTextContent(
      "The kernel 6.8.0-155-generic cannot limit disk space. If the server starts with it, it starts without limits.",
    );
    expect(screen.getByRole("button", { name: "Leave them off after all" })).toBeVisible();
  });

  it("says which projects are not counted", async () => {
    const message = "Not all files of shop are counted: input/output error.";
    setup({ state: QuotaState.ON, fileSystem: "xfs", mount: "/", message });
    expect(await screen.findByText(/^Not all files of shop/)).toHaveTextContent(
      `${message} What is not counted has no limit.`,
    );
  });

  it("says why a server cannot have them", async () => {
    setup({ state: QuotaState.IMPOSSIBLE, message: "This server is a container." });
    expect(await screen.findByText(/^This server is a container\./)).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("changes nothing for those who may only look", async () => {
    setup({ state: QuotaState.RESTART_TO_TURN_ON }, { canManage: false });
    expect(await screen.findByText(/hold once it has started again/)).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });
});
