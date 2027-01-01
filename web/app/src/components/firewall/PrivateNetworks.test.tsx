// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  FirewallService,
  GetFirewallResponseSchema,
  type InsideAddress,
  type SetInsideAddressesRequest,
} from "@innkeeper/api";
import { Rules } from "@innkeeper/ui";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { PrivateNetworks } from "./PrivateNetworks.tsx";

function show(answer: MessageInitShape<typeof GetFirewallResponseSchema>, canManage = true) {
  let { inside } = create(GetFirewallResponseSchema, answer);
  const set = vi.fn((r: SetInsideAddressesRequest) => {
    if (r.addresses.some((a: InsideAddress) => a.address === "192.0.2.7")) {
      throw new ConnectError("192.0.2.7 is not in a private network", Code.InvalidArgument);
    }
    inside = r.addresses;
    return {};
  });
  const view = renderWithApi(
    <StepUpProvider>
      <Rules label="What guards it">
        <PrivateNetworks nodeId="n1" canManage={canManage} />
      </Rules>
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      service(FirewallService, {
        getFirewall: () => create(GetFirewallResponseSchema, { ...answer, inside }),
        setInsideAddresses: set,
      });
    }),
  );
  return { ...view, set };
}

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
const click = (name: string) => fireEvent.click(screen.getByRole("button", { name }));

describe("PrivateNetworks", () => {
  it("opens an address for customers' projects, and closes it", async () => {
    const { container, set } = show({ customers: true });
    expect(await screen.findByText("Projects of customers reach none of them")).toBeVisible();
    click("Open an address…");
    await expectAccessible(await screen.findByRole("dialog", { name: "Open an address" }));
    click("Open it");
    expect(await screen.findByText("Enter an address, such as 10.0.0.5.")).toBeVisible();
    type("Address", "192.0.2.7");
    click("Open it");
    expect(await screen.findByText(/is not in a private network/)).toBeVisible();
    type("Address", "10.0.0.5");
    type("What is there", "The database");
    click("Open it");
    const list = await screen.findByRole("list", { name: "Open for customers’ projects" });
    expect(list).toHaveTextContent("10.0.0.5 The database");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.queryByText(/is not in a private network/)).toBeNull();
    expect(screen.getByText("Projects of customers reach one address there")).toBeVisible();
    await expectAccessible(container);
    click("Close 10.0.0.5");
    await waitFor(() =>
      expect(screen.queryByRole("list", { name: "Open for customers’ projects" })).toBeNull(),
    );
    expect(set.mock.calls.at(-1)?.[0]).toMatchObject({ nodeId: "n1", addresses: [] });
  });

  it("only shows them to those who may not manage servers", async () => {
    show({ customers: true, inside: [{ address: "10.0.0.5" }] }, false);
    expect(await screen.findByText("10.0.0.5")).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("says nothing without customers", async () => {
    const { container } = show({});
    await new Promise((r) => setTimeout(r, 50));
    expect(container).toHaveTextContent("");
  });
});
