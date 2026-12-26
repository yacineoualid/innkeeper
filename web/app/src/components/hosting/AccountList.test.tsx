// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AccountDiskSchema,
  AccountSchema,
  AccountState,
  HostingService,
  KeepAccountResponseSchema,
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

const leaving = create(AccountSchema, {
  ...shop,
  id: "a4",
  name: "leaving",
  state: AccountState.LAST_BACKUP,
});

function server(
  onUpdate = vi.fn(),
  onRemove = vi.fn(),
  accounts = [blog, old, shop],
  backedUp = false,
  onKeep = vi.fn(),
) {
  return createRouterTransport(({ service }) => {
    service(HostingService, {
      listAccounts: () => create(ListAccountsResponseSchema, { accounts, backedUp }),
      keepAccount: (req) => {
        onKeep(req.id);
        return create(KeepAccountResponseSchema, {});
      },
      updateAccount: (req: UpdateAccountRequest) => {
        onUpdate(req);
        return create(UpdateAccountResponseSchema, { account: shop });
      },
      removeAccount: (req) => {
        onRemove(req);
        return create(RemoveAccountResponseSchema, {});
      },
    });
  });
}

function renderList(canManage: boolean, onUpdate = vi.fn(), onRemove = vi.fn()) {
  renderFrom(server(onUpdate, onRemove), canManage);
}

function renderFrom(transport: ReturnType<typeof server>, canManage = true) {
  renderWithApi(
    <StepUpProvider>
      <AccountList canManage={canManage} />
    </StepUpProvider>,
    transport,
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

  it("shows the disk space, sorts by it, and says where a limit does not hold", async () => {
    const onUpdate = vi.fn();
    const big = create(AccountSchema, {
      ...shop,
      disk: create(AccountDiskSchema, { usedBytes: 3n << 30n, files: 10n }),
      diskLimited: true,
    });
    const waiting = create(AccountSchema, {
      ...blog,
      limits: create(LimitsSchema, {
        cpuPercent: 50,
        memoryBytes: 512n << 20n,
        processes: 20,
        diskBytes: 10n << 30n,
      }),
    });
    renderFrom(server(onUpdate, vi.fn(), [waiting, big]));
    expect(within(await item("shop")).getByText("Disk space: 3.0 GiB, no limit")).toBeVisible();
    const idle = await item("blog");
    expect(idle).toHaveTextContent("Disk space: Up to 10.0 GiB. It does not hold yet:");
    expect(
      within(idle).getByRole("link", { name: "turn on the disk limits of web-1" }),
    ).toHaveAttribute("href", "/console/servers/n1");

    const names = () =>
      screen.getAllByText(/^(shop|blog)$/, { selector: "p.font-medium" }).map((e) => e.textContent);
    expect(names()).toEqual(["blog", "shop"]);
    fireEvent.change(screen.getByLabelText("Sort by"), { target: { value: "disk" } });
    expect(names()).toEqual(["shop", "blog"]);

    fireEvent.click(screen.getByRole("button", { name: "Change the limits of blog" }));
    const form = screen.getByRole("form", { name: "Limits of blog" });
    const field = within(form).getByLabelText("Disk space (GiB)");
    expect(field).toHaveValue(10);
    expect(within(form).getByText(/Disk limits are off on the server/)).toBeVisible();
    fireEvent.change(field, { target: { value: "" } });
    expect(within(form).queryByText(/Disk limits are off on the server/)).not.toBeInTheDocument();
    fireEvent.click(within(form).getByRole("button", { name: "Save limits" }));
    await waitFor(() => expect(onUpdate).toHaveBeenCalledTimes(1));
    // No limit is said, not left out.
    const req = onUpdate.mock.calls[0]?.[0] as UpdateAccountRequest;
    expect(req.limits?.diskBytes).toBe(0n);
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
      screen.getByText(
        /deletes its Linux user and its home directory on web-1.*no place for backups/,
      ),
    ).toBeInTheDocument();
    expect(screen.queryByRole("radio")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Keep" }));
    expect(onRemove).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "Remove shop" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove shop" }));
    await waitFor(() => expect(onRemove).toHaveBeenCalledTimes(1));
    expect(onRemove.mock.calls[0]?.[0]).toMatchObject({
      id: "a1",
      skipLastBackup: false,
      deleteBackups: false,
    });
  });

  it("asks what is to become of the backups", async () => {
    const onRemove = vi.fn();
    renderFrom(server(vi.fn(), onRemove, [shop], true));
    for (const [choice, want] of [
      [undefined, { skipLastBackup: false, deleteBackups: false }],
      [/^Remove it now(?!,)/, { skipLastBackup: true, deleteBackups: false }],
      [/^Remove it now, with its backups/, { skipLastBackup: false, deleteBackups: true }],
    ] as const) {
      onRemove.mockClear();
      fireEvent.click(await screen.findByRole("button", { name: "Remove shop" }));
      expect(screen.getByRole("radio", { name: /^Back it up a last time first/ })).toBeChecked();
      if (choice) fireEvent.click(screen.getByRole("radio", { name: choice }));
      fireEvent.click(screen.getByRole("button", { name: "Remove shop" }));
      await waitFor(() => expect(onRemove).toHaveBeenCalledTimes(1));
      expect(onRemove.mock.calls[0]?.[0]).toMatchObject(want);
      await waitFor(() => expect(screen.queryByRole("radio")).not.toBeInTheDocument());
    }
  });

  it("keeps an account that waits for its last backup, or removes it now", async () => {
    const onKeep = vi.fn();
    const onRemove = vi.fn();
    renderFrom(server(vi.fn(), onRemove, [leaving], true, onKeep));
    const li = await item("leaving");
    expect(within(li).getByText("Last backup")).toBeInTheDocument();
    expect(within(li).getByText(/backed up a last time/)).toBeInTheDocument();
    expect(within(li).queryByRole("button", { name: /Change/ })).not.toBeInTheDocument();
    fireEvent.click(within(li).getByRole("button", { name: "Keep leaving" }));
    await waitFor(() => expect(onKeep).toHaveBeenCalledWith("a4"));
    fireEvent.click(within(li).getByRole("button", { name: "Remove leaving now" }));
    expect(within(li).getAllByRole("radio")).toHaveLength(2);
    fireEvent.click(within(li).getByRole("button", { name: "Remove leaving" }));
    await waitFor(() => expect(onRemove).toHaveBeenCalledTimes(1));
    expect(onRemove.mock.calls[0]?.[0]).toMatchObject({ skipLastBackup: true });
  });

  it("says why an account was not removed", async () => {
    const stayed = create(AccountSchema, { ...shop, removalProblem: "No space." });
    renderFrom(server(vi.fn(), vi.fn(), [stayed], true));
    expect(await screen.findByText(/shop was not removed\. No space\./)).toBeInTheDocument();
  });

  it("offers only removal when the server is gone", async () => {
    renderList(true);
    const gone = await item("old");
    expect(within(gone).queryByRole("button", { name: /Change/ })).not.toBeInTheDocument();
    fireEvent.click(within(gone).getByRole("button", { name: "Remove old" }));
    expect(within(gone).getByText(/nothing on it changes/)).toBeInTheDocument();
  });
});
