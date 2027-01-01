// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type AddSshKeyRequest,
  AddSshKeyResponseSchema,
  ListSshKeysResponseSchema,
  RemoveSshKeyResponseSchema,
  SshConnectionSchema,
  type SshKey,
  SshKeySchema,
  SshKeyService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { SshKeys } from "./SshKeys.tsx";

const laptop = create(SshKeySchema, {
  id: "k1",
  projectId: "a1",
  projectName: "alice",
  name: "Ada's laptop",
  type: "ssh-ed25519",
  fingerprint: "SHA256:uNiVztksCsDhcc0u9e8BujQXVUpKZIDTMczCvj3tD2s",
  createdBy: "Ada Admin",
  createdAt: timestampFromDate(new Date("2026-12-19T10:00:00Z")),
});

const publicKey =
  "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl ci@deploy";

function api(
  calls: Record<string, (req: unknown) => void>,
  host = "203.0.113.10",
  me?: Parameters<typeof signedIn>[1],
) {
  let keys: SshKey[] = [laptop];
  return createRouterTransport(({ service }) => {
    signedIn(service, me);
    service(SshKeyService, {
      listSshKeys: () =>
        create(ListSshKeysResponseSchema, {
          keys,
          connection: create(SshConnectionSchema, {
            user: "alice",
            host,
            port: 2222,
            hostKeys: ["ED25519 SHA256:hostkeyfingerprint"],
          }),
        }),
      addSshKey: (req: AddSshKeyRequest) => {
        calls.add?.(req);
        if (req.name === "taken") {
          throw new ConnectError("the project already has this key", Code.AlreadyExists);
        }
        const k = create(SshKeySchema, { ...laptop, id: "k2", name: req.name, createdBy: "Olive" });
        keys = [...keys, k];
        return create(AddSshKeyResponseSchema, { key: k });
      },
      removeSshKey: (req) => {
        calls.remove?.(req);
        keys = keys.filter((k) => k.id !== req.id);
        return create(RemoveSshKeyResponseSchema, {});
      },
    });
  });
}

function show(
  calls: Record<string, (req: unknown) => void>,
  canManage = true,
  host?: string,
  me?: Parameters<typeof signedIn>[1],
) {
  renderWithApi(
    <StepUpProvider>
      <SshKeys projectId="a1" canManage={canManage} />
    </StepUpProvider>,
    api(calls, host, me),
  );
}

describe("SshKeys", () => {
  it("shows how to connect, and the project's keys", async () => {
    show({}, false);
    expect(await screen.findByLabelText("SSH command")).toHaveValue(
      "ssh -p 2222 alice@203.0.113.10",
    );
    expect(screen.getByText(/port 2222/)).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "Server's host keys" })).toHaveTextContent(
      "ED25519 SHA256:hostkeyfingerprint",
    );
    const list = screen.getByRole("list", { name: "SSH keys" });
    expect(within(list).getByRole("heading", { name: "Ada's laptop" })).toBeInTheDocument();
    expect(within(list).getByText("Ed25519")).toBeInTheDocument();
    expect(within(list).getByText(laptop.fingerprint)).toBeInTheDocument();
    expect(within(list).getByText(/Added by Ada Admin/)).toBeInTheDocument();
    // Readers get no form and no buttons.
    expect(screen.queryByRole("form", { name: "New SSH key" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Remove/ })).not.toBeInTheDocument();
    await expectAccessible();
  });

  it("says where to set the address when the server has none", async () => {
    show({}, true, "");
    expect(await screen.findByText(/public IPv4 address in the settings/)).toBeInTheDocument();
    expect(screen.queryByLabelText("SSH command")).not.toBeInTheDocument();
  });

  it("sends a customer to their host for the address", async () => {
    show({}, true, "", { customers: [{ name: "Annas" }] });
    expect(await screen.findByText(/Ask your host for the address/)).toBeInTheDocument();
  });

  it("adds a key, and keeps a private key in the browser", async () => {
    const add = vi.fn();
    show({ add });
    fireEvent.click(await screen.findByRole("button", { name: "Add a key" }));
    const form = await screen.findByRole("form", { name: "New SSH key" });
    fireEvent.click(within(form).getByRole("button", { name: "Add key" }));
    expect(await within(form).findByText(/Enter a name/)).toBeInTheDocument();
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "CI deploy" } });
    fireEvent.change(within(form).getByLabelText("Public key"), {
      target: {
        value: "-----BEGIN OPENSSH PRIVATE KEY-----\nb3Bl\n-----END OPENSSH PRIVATE KEY-----",
      },
    });
    fireEvent.click(within(form).getByRole("button", { name: "Add key" }));
    expect(await within(form).findByText(/This is a private key/)).toBeInTheDocument();
    expect(add).not.toHaveBeenCalled();
    await expectAccessible();

    fireEvent.change(within(form).getByLabelText("Public key"), {
      target: { value: ` ${publicKey}\n` },
    });
    fireEvent.click(within(form).getByRole("button", { name: "Add key" }));
    await waitFor(() =>
      expect(add).toHaveBeenCalledWith(
        expect.objectContaining({ projectId: "a1", name: "CI deploy", publicKey }),
      ),
    );
    expect(await screen.findByRole("heading", { name: "CI deploy" })).toBeInTheDocument();
    expect(form).not.toBeInTheDocument();
  });

  it("shows the control plane's refusal", async () => {
    show({});
    fireEvent.click(await screen.findByRole("button", { name: "Add a key" }));
    const form = await screen.findByRole("form", { name: "New SSH key" });
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "taken" } });
    fireEvent.change(within(form).getByLabelText("Public key"), { target: { value: publicKey } });
    fireEvent.click(within(form).getByRole("button", { name: "Add key" }));
    expect(await within(form).findByText("The project already has this key.")).toBeInTheDocument();
  });

  it("removes a key after a confirmation", async () => {
    const remove = vi.fn();
    show({ remove });
    fireEvent.click(await screen.findByRole("button", { name: "Remove the key Ada's laptop" }));
    expect(screen.getByText(/stops signing in once the server applies/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Remove key" }));
    await waitFor(() => expect(remove).toHaveBeenCalledWith(expect.objectContaining({ id: "k1" })));
    expect(await screen.findByText(/No keys yet/)).toBeInTheDocument();
  });
});
