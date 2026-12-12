// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AccountSchema,
  AccountState,
  HostingService,
  LimitsSchema,
  ListAccountsResponseSchema,
  RemoveAccountResponseSchema,
  type UpdateAccountRequest,
  UpdateAccountResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { renderWithApi } from "../test-utils.tsx";
import { AccountList } from "./AccountList.tsx";

const created = timestampFromDate(new Date("2026-12-12T12:00:00Z"));
const changed = timestampFromDate(new Date("2026-12-12T13:00:00Z"));

const shop = create(AccountSchema, {
  id: "a1",
  name: "shop",
  uid: 100000,
  home: "/home/shop",
  nodeId: "n1",
  nodeName: "web-1",
  limits: create(LimitsSchema, { cpuPercent: 100, memoryBytes: 1n << 30n, processes: 100 }),
  state: AccountState.READY,
  createdAt: created,
  updatedAt: changed,
});

const blog = create(AccountSchema, {
  id: "a2",
  name: "blog",
  uid: 100001,
  home: "/home/blog",
  nodeId: "n1",
  nodeName: "web-1",
  limits: create(LimitsSchema, { cpuPercent: 50, memoryBytes: 512n << 20n, processes: 20 }),
  state: AccountState.FAILED,
  reason: "NameTaken",
  message: "a user named blog already exists on the server",
  createdAt: created,
  updatedAt: created,
});

const old = create(AccountSchema, {
  id: "a3",
  name: "old",
  uid: 100002,
  home: "/home/old",
  nodeId: "n2",
  nodeName: "web-2",
  limits: create(LimitsSchema, { cpuPercent: 100, memoryBytes: 1n << 30n, processes: 100 }),
  state: AccountState.SERVER_REMOVED,
  createdAt: created,
});

function server(onUpdate = vi.fn(), onRemove = vi.fn()) {
  return createRouterTransport(({ service }) => {
    service(HostingService, {
      listAccounts: () => create(ListAccountsResponseSchema, { accounts: [blog, old, shop] }),
      updateAccount: (req: UpdateAccountRequest) => {
        onUpdate(req);
        return create(UpdateAccountResponseSchema, { account: shop });
      },
      removeAccount: (req) => {
        onRemove(req.id);
        return create(RemoveAccountResponseSchema, {});
      },
    });
  });
}

function renderList(canManage: boolean, onUpdate = vi.fn(), onRemove = vi.fn()) {
  renderWithApi(
    <StepUpProvider>
      <AccountList canManage={canManage} />
    </StepUpProvider>,
    server(onUpdate, onRemove),
  );
}

async function item(name: string) {
  const list = await screen.findByRole("list", { name: "Hosting accounts" });
  const found = within(list)
    .getAllByRole("listitem")
    .find((li) => within(li).queryByText(name, { selector: "p.font-medium" }));
  if (!found) throw new Error(`no account ${name}`);
  return found;
}

describe("AccountList", () => {
  it("shows each account's server, limits and state", async () => {
    renderList(false);
    const first = await item("shop");
    expect(screen.getByText("3 accounts")).toBeInTheDocument();
    expect(within(first).getByText("UID 100000 · web-1 · /home/shop")).toBeInTheDocument();
    expect(within(first).getByText("1 CPU · 1.0 GiB memory · 100 processes")).toBeInTheDocument();
    expect(within(first).getByText("Ready")).toBeInTheDocument();
    expect(within(first).getByText(/^Created .* · Changed /)).toBeInTheDocument();

    const failed = await item("blog");
    expect(within(failed).getByText("Failed")).toBeInTheDocument();
    expect(within(failed).getByRole("alert")).toHaveTextContent(
      "A user named blog already exists on the server. (NameTaken)",
    );
    expect(within(failed).queryByText(/Changed/)).not.toBeInTheDocument();
    expect(within(await item("old")).getByText("Server removed")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Remove|Change/ })).not.toBeInTheDocument();
  });

  it("changes the limits", async () => {
    const onUpdate = vi.fn();
    renderList(true, onUpdate);
    fireEvent.click(await screen.findByRole("button", { name: "Change the limits of shop" }));
    const form = screen.getByRole("form", { name: "Limits of shop" });
    expect(within(form).getByLabelText("Memory (MiB)")).toHaveValue(1024);

    fireEvent.change(within(form).getByLabelText("CPU (percent)"), { target: { value: "5" } });
    fireEvent.click(within(form).getByRole("button", { name: "Save limits" }));
    expect(within(form).getByRole("alert")).toHaveTextContent(/^CPU must be a whole number/);
    expect(onUpdate).not.toHaveBeenCalled();

    fireEvent.change(within(form).getByLabelText("CPU (percent)"), { target: { value: "250" } });
    fireEvent.change(within(form).getByLabelText("Memory (MiB)"), { target: { value: "2048" } });
    fireEvent.click(within(form).getByRole("button", { name: "Save limits" }));
    await waitFor(() => expect(onUpdate).toHaveBeenCalledTimes(1));
    const req = onUpdate.mock.calls[0]?.[0] as UpdateAccountRequest;
    expect(req.id).toBe("a1");
    expect(req.limits?.cpuPercent).toBe(250);
    expect(req.limits?.memoryBytes).toBe(2n << 30n);
    expect(req.limits?.processes).toBe(100);
    await waitFor(() => expect(screen.queryByRole("form")).not.toBeInTheDocument());
  });

  it("closes the form without a request when nothing changed", async () => {
    const onUpdate = vi.fn();
    renderList(true, onUpdate);
    fireEvent.click(await screen.findByRole("button", { name: "Change the limits of shop" }));
    fireEvent.click(screen.getByRole("button", { name: "Save limits" }));
    await waitFor(() => expect(screen.queryByRole("form")).not.toBeInTheDocument());
    expect(onUpdate).not.toHaveBeenCalled();
  });

  it("removes an account after a warning", async () => {
    const onRemove = vi.fn();
    renderList(true, vi.fn(), onRemove);
    fireEvent.click(await screen.findByRole("button", { name: "Remove shop" }));
    expect(
      screen.getByText(/deletes its Linux user and its home directory on web-1/),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Keep" }));
    expect(onRemove).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "Remove shop" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove shop" }));
    await waitFor(() => expect(onRemove).toHaveBeenCalledWith("a1"));
  });

  it("offers only removal when the server is gone", async () => {
    renderList(true);
    const gone = await item("old");
    expect(within(gone).queryByRole("button", { name: /Change/ })).not.toBeInTheDocument();
    fireEvent.click(within(gone).getByRole("button", { name: "Remove old" }));
    expect(within(gone).getByText(/nothing on it changes/)).toBeInTheDocument();
  });
});
