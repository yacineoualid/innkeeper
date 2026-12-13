// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AccountSchema,
  type CreateAccountRequest,
  CreateAccountResponseSchema,
  HostingService,
  LimitsSchema,
  ListAccountsResponseSchema,
  ServerSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { renderWithApi } from "../test-utils.tsx";
import { CreateAccount } from "./CreateAccount.tsx";

const defaults = create(LimitsSchema, { cpuPercent: 100, memoryBytes: 1n << 30n, processes: 100 });

const servers = [
  create(ServerSchema, { id: "n2", name: "web-2", online: true, accounts: 0 }),
  create(ServerSchema, { id: "n1", name: "web-1", online: false, accounts: 3 }),
];

function server(onCreate: (req: CreateAccountRequest) => void, withServers = true) {
  return createRouterTransport(({ service }) => {
    service(HostingService, {
      listAccounts: () =>
        create(ListAccountsResponseSchema, {
          servers: withServers ? servers : [],
          defaultLimits: defaults,
        }),
      createAccount: (req) => {
        onCreate(req);
        if (req.name === "taken") {
          throw new ConnectError("an account named taken exists", Code.AlreadyExists);
        }
        return create(CreateAccountResponseSchema, {
          account: create(AccountSchema, { name: req.name, nodeName: "web-2", uid: 100004 }),
        });
      },
    });
  });
}

describe("CreateAccount", () => {
  it("creates an account with the default limits on the chosen server", async () => {
    const onCreate = vi.fn();
    renderWithApi(<CreateAccount />, server(onCreate));
    await waitFor(() => expect(screen.getByLabelText("Memory (MiB)")).toHaveValue(1024));
    expect(screen.getByLabelText("CPU (percent)")).toHaveValue(100);
    expect(screen.getByLabelText("Processes")).toHaveValue(100);
    expect(screen.getByRole("option", { name: "web-2 (online, 0 accounts)" })).toBeInTheDocument();
    expect(screen.getByRole("option", { name: "web-1 (offline, 3 accounts)" })).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "shop" } });
    fireEvent.change(screen.getByLabelText("Server"), { target: { value: "n2" } });
    fireEvent.change(screen.getByLabelText("Processes"), { target: { value: "200" } });
    fireEvent.click(screen.getByRole("button", { name: "Create account" }));

    await waitFor(() => expect(onCreate).toHaveBeenCalledTimes(1));
    const req = onCreate.mock.calls[0]?.[0] as CreateAccountRequest;
    expect(req.name).toBe("shop");
    expect(req.nodeId).toBe("n2");
    expect(req.limits?.cpuPercent).toBe(100);
    expect(req.limits?.memoryBytes).toBe(1n << 30n);
    expect(req.limits?.processes).toBe(200);
    expect(
      await screen.findByText(/shop was created on web-2 with UID 100004/),
    ).toBeInTheDocument();
    expect(screen.getByLabelText("Name")).toHaveValue("");
  });

  it("checks the name before asking the control plane", async () => {
    const onCreate = vi.fn();
    renderWithApi(<CreateAccount />, server(onCreate));
    await waitFor(() => expect(screen.getByLabelText("CPU (percent)")).toHaveValue(100));
    fireEvent.click(screen.getByRole("button", { name: "Create account" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Enter a name.");
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "My-Shop" } });
    fireEvent.click(screen.getByRole("button", { name: "Create account" }));
    expect(screen.getByRole("alert")).toHaveTextContent(/lowercase letters and digits/);
    expect(onCreate).not.toHaveBeenCalled();
  });

  it("shows the control plane's refusal", async () => {
    renderWithApi(<CreateAccount />, server(vi.fn()));
    await waitFor(() => expect(screen.getByLabelText("CPU (percent)")).toHaveValue(100));
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "taken" } });
    fireEvent.click(screen.getByRole("button", { name: "Create account" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("An account named taken exists.");
  });

  it("points to the Servers page when there is no web server", async () => {
    renderWithApi(<CreateAccount />, server(vi.fn(), false));
    expect(await screen.findByRole("link", { name: "Add a web server" })).toHaveAttribute(
      "href",
      "/console/servers",
    );
    expect(screen.queryByRole("button", { name: "Create account" })).not.toBeInTheDocument();
  });
});
