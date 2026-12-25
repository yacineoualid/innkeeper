// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AddCopyResponseSchema,
  GetNameServersResponseSchema,
  NameServerService,
  RemoveCopyResponseSchema,
  SetServerAddressesResponseSchema,
  ShowCopyKeyResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { NameServers } from "./NameServers.tsx";

const key = {
  name: "innkeeper-abc",
  algorithm: "hmac-sha256",
  secret: "c2VjcmV0",
  addresses: ["192.0.2.10"],
};
const copy = {
  id: "c1",
  name: "ns.backup.example",
  addresses: ["198.51.100.20"],
  keyName: key.name,
};
const main = {
  nodeId: "n1",
  name: "main",
  online: true,
  inSetup: true,
  publicIpv4: "192.0.2.10",
};
const alone = {
  names: ["ns1.host.example", "ns2.host.example"].map((name) => ({
    name,
    nodeId: "n1",
    nodeName: "main",
    addresses: ["192.0.2.10"],
    found: ["192.0.2.10"],
    leadsThere: true,
  })),
  servers: [main],
  oneAddress: true,
};

type State = Exclude<MessageInitShape<typeof GetNameServersResponseSchema>, { $typeName: unknown }>;

function show(state: State, canManage = true) {
  let now = create(GetNameServersResponseSchema, state);
  const calls = { addresses: vi.fn(), add: vi.fn(), remove: vi.fn() };
  const { container } = renderWithApi(
    <StepUpProvider>
      <NameServers canManage={canManage} />
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      service(NameServerService, {
        getNameServers: () => now,
        setServerAddresses: (req) => {
          calls.addresses(req);
          if (req.publicIpv4 === "nowhere") {
            throw new ConnectError('"nowhere" is not an IPv4 address', Code.InvalidArgument);
          }
          return create(SetServerAddressesResponseSchema);
        },
        addCopy: (req) => {
          calls.add(req);
          now = create(GetNameServersResponseSchema, { ...state, copies: [copy] });
          return create(AddCopyResponseSchema, { copy, key });
        },
        showCopyKey: () => create(ShowCopyKeyResponseSchema, { key }),
        removeCopy: (req) => {
          calls.remove(req.id);
          now = create(GetNameServersResponseSchema, { ...state, copies: [] });
          return create(RemoveCopyResponseSchema);
        },
      });
    }),
  );
  return { ...calls, container };
}

const click = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

describe("NameServers", () => {
  it("shows nothing without names of one's own", async () => {
    const { container } = show({});
    await waitFor(() => expect(container).toHaveTextContent(""));
    expect(screen.queryByText("Name servers")).toBeNull();
  });

  it("says that one server goes by all names", async () => {
    show(alone);
    expect(await screen.findByText("All names lead to one server")).toBeInTheDocument();
    expect(screen.getAllByText("Leads there")).toHaveLength(2);
    expect(screen.queryByText("Other servers")).toBeNull();
    await expectAccessible();
  });

  it("says what to enter for a name, and takes a server's address", async () => {
    const calls = show({
      names: [
        ...alone.names.slice(0, 1),
        {
          name: "ns2.host.example",
          nodeName: "second",
          addresses: ["198.51.100.7"],
          found: ["192.0.2.10"],
        },
        { name: "ns3.host.example", addresses: ["198.51.100.7"] },
      ],
      servers: [
        main,
        { nodeId: "n2", name: "second", publicIpv4: "198.51.100.7", online: true },
        { nodeId: "n3", name: "third", nameless: true },
      ],
    });
    const names = await screen.findByRole("list", { name: "Names" });
    expect(within(names).getByText("Leads elsewhere")).toBeInTheDocument();
    expect(within(names).getByText("Not found")).toBeInTheDocument();
    expect(
      within(names).getByText(/It leads to 192.0.2.10 now. Enter 198.51.100.7 for it/),
    ).toBeInTheDocument();
    expect(screen.getByText(/It has no address that others can reach/)).toBeInTheDocument();
    expect(screen.getByText("Silent")).toBeInTheDocument();
    await expectAccessible();
    click("Change the address of second");
    expect(screen.getByLabelText("IPv4 address")).toHaveValue("198.51.100.7");
    type("IPv4 address", "nowhere");
    click("Save");
    expect(await screen.findByText(/"nowhere" is not an IPv4 address/)).toBeInTheDocument();
    type("IPv4 address", "203.0.113.9");
    click("Save");
    await waitFor(() => expect(screen.queryByLabelText("IPv4 address")).toBeNull());
    expect(calls.addresses).toHaveBeenLastCalledWith(
      expect.objectContaining({ nodeId: "n2", publicIpv4: "203.0.113.9" }),
    );
  });

  it("adds a name server elsewhere, shows its key, and removes it", async () => {
    const calls = show(alone);
    await screen.findByText("Name servers elsewhere");
    click("Add one elsewhere");
    type("Its name", "ns.backup.example");
    type("Its addresses", "198.51.100.20, 2001:db8::20");
    click("Add it and make a key");
    expect(await screen.findByLabelText("Secret")).toHaveValue("c2VjcmV0");
    expect(screen.getByLabelText("Copy from")).toHaveValue("192.0.2.10");
    expect(calls.add.mock.calls[0]?.[0].addresses).toEqual(["198.51.100.20", "2001:db8::20"]);
    await expectAccessible();
    click("Remove ns.backup.example…");
    click("Remove ns.backup.example");
    await waitFor(() => expect(screen.queryByText("ns.backup.example")).toBeNull());
    expect(calls.remove).toHaveBeenCalledWith("c1");
  });

  it("shows a key again", async () => {
    show({ ...alone, copies: [copy] });
    await screen.findByText("ns.backup.example");
    expect(screen.queryByLabelText("Secret")).toBeNull();
    click("Show the key of ns.backup.example");
    expect(await screen.findByLabelText("Secret")).toHaveValue("c2VjcmV0");
  });

  it("shows readers no buttons", async () => {
    show({ ...alone, copies: [copy] }, false);
    await screen.findByText("ns.backup.example");
    expect(screen.queryByRole("button")).toBeNull();
  });
});
