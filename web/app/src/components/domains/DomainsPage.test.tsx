// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type ConnectRegistrarRequest,
  type Registrar,
  RegistrarKind,
  RegistrarSchema,
  RegistrarService,
  SellerService,
  TldService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { registrarInfo, registrars } from "../../lib/registrars.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { DomainsPage } from "./DomainsPage.tsx";

type Fields = Omit<MessageInitShape<typeof RegistrarSchema>, "$typeName" | "$unknown">;

const openprovider: Fields = {
  id: "r1",
  kind: RegistrarKind.OPENPROVIDER,
  accountId: "4711",
  accountName: "Ada Hosting GmbH",
  username: "innkeeper@ada.example",
  balance: { units: 4550n, currency: "EUR" },
  connectedAt: timestampFromMs(Date.UTC(2027, 0, 4, 10)),
  checkedAt: timestampFromMs(Date.UTC(2027, 0, 4, 11)),
};

function page(before: Fields[], canManage = true) {
  let all: Registrar[] = before.map((r) => create(RegistrarSchema, r));
  const calls = { connected: [] as ConnectRegistrarRequest[], checked: [] as string[] };
  const transport = createRouterTransport(({ service }) => {
    service(TldService, { listTlds: () => ({ currency: "EUR" }) });
    service(SellerService, { listCurrencies: () => ({}) });
    service(RegistrarService, {
      listRegistrars: () => ({ registrars: all }),
      connectRegistrar: (req) => {
        if (req.secret === "wrong") {
          throw new ConnectError("OpenSRS does not take this name and key", Code.InvalidArgument);
        }
        calls.connected.push(req);
        const { kind, username, trial } = req;
        const made = create(RegistrarSchema, {
          ...openprovider,
          kind,
          username,
          trial,
          id: `new-${kind}`,
        });
        all = [...all.filter((r) => r.kind !== req.kind), made];
        return { registrar: made };
      },
      checkRegistrar: (req) => {
        calls.checked.push(req.id);
        all = all.map((r) => create(RegistrarSchema, { ...r, problem: "" }));
        return { registrar: all[0] };
      },
      disconnectRegistrar: (req) => {
        all = all.filter((r) => r.id !== req.id);
        return {};
      },
    });
  });
  const view = renderWithApi(
    <StepUpProvider>
      <DomainsPage canManage={canManage} />
    </StepUpProvider>,
    transport,
  );
  return { calls, ...view };
}

describe("the accounts with registrars", () => {
  it("connects one, and says what is missing", async () => {
    const { calls, container } = page([]);
    fireEvent.click(await screen.findByRole("button", { name: "Connect OpenSRS…" }));
    const form = screen.getByRole("form", { name: "Connect OpenSRS" });
    await expectAccessible(container);
    expect(form).toHaveTextContent("OpenSRS takes calls from no others");
    fireEvent.click(within(form).getByRole("button", { name: "Connect" }));
    expect(
      await within(form).findByText("Enter both: the reseller name and the key."),
    ).toBeVisible();
    fireEvent.change(within(form).getByLabelText("Reseller name"), { target: { value: "ada" } });
    const key = within(form).getByLabelText("Key");
    expect(key).toHaveAttribute("type", "password");
    fireEvent.change(key, { target: { value: "wrong" } });
    fireEvent.click(within(form).getByRole("button", { name: "Connect" }));
    expect(await within(form).findByText(/does not take this name and key/)).toBeVisible();
    fireEvent.click(within(form).getByRole("checkbox", { name: /for trying out/ }));
    expect(form).toHaveTextContent("called Horizon");
    fireEvent.change(key, { target: { value: "right" } });
    fireEvent.click(within(form).getByRole("button", { name: "Connect" }));
    expect(await screen.findByText("This is for trying out")).toBeVisible();
    expect(calls.connected).toMatchObject([
      { kind: RegistrarKind.OPENSRS, username: "ada", secret: "right", trial: true },
    ]);
    // The other one can still be connected.
    expect(screen.getByRole("heading", { name: "Another registrar" })).toBeVisible();
    expect(screen.queryByRole("button", { name: "Connect OpenSRS…" })).toBeNull();
  });

  it("shows how much money is there, and what is wrong", async () => {
    const { calls, container } = page([
      {
        ...openprovider,
        problem: "Openprovider does not take this name and password.",
        problemSince: timestampFromMs(Date.UTC(2027, 0, 4, 9)),
      },
    ]);
    expect(await screen.findByText("Ada Hosting GmbH (4711)", { exact: false })).toBeVisible();
    expect(screen.getByText("€45.50")).toBeVisible();
    expect(screen.getByText(/nobody can order a domain here/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Look again" }));
    await waitFor(() => expect(screen.queryByText(/nobody can order/)).toBeNull());
    expect(calls.checked).toEqual(["r1"]);
  });

  it("says what has to be renewed soon, and whether the money reaches", async () => {
    const one = page([
      { ...openprovider, renews: 1, renewsFor: { units: 1052n, currency: "EUR" } },
    ]);
    expect(await screen.findByText("1 domain", { exact: false })).toHaveTextContent(
      "1 domain for €10.52",
    );
    expect(screen.queryByText(/^Put money into your account/)).toBeNull();
    one.unmount();
    const two = page([
      { ...openprovider, renews: 12, renewsFor: { units: 12624n, currency: "EUR" } },
    ]);
    expect(await screen.findByText("Put money into your account at Openprovider")).toBeVisible();
    two.unmount();
    // Nobody compares two currencies.
    page([{ ...openprovider, renews: 12, renewsFor: { units: 12624n, currency: "USD" } }]);
    expect(await screen.findByText("12 domains", { exact: false })).toBeVisible();
    expect(screen.queryByText(/^Put money into your account/)).toBeNull();
  });

  it("takes another password, and forgets the account", async () => {
    const { calls } = page([openprovider]);
    fireEvent.click(await screen.findByRole("button", { name: "Replace the password…" }));
    const form = screen.getByRole("form", { name: "Connect Openprovider" });
    expect(within(form).getByLabelText("Name")).toHaveValue("innkeeper@ada.example");
    // It stays an account of the same kind.
    expect(within(form).queryByRole("checkbox")).toBeNull();
    fireEvent.change(within(form).getByLabelText("Password"), { target: { value: "another" } });
    fireEvent.click(within(form).getByRole("button", { name: "Replace it" }));
    await waitFor(() =>
      expect(calls.connected).toMatchObject([{ secret: "another", trial: false }]),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Disconnect…" }));
    fireEvent.click(screen.getByRole("button", { name: "Disconnect Openprovider" }));
    expect(await screen.findByRole("heading", { name: "Sell domains" })).toBeVisible();
  });

  it("only shows to those who may not change it", async () => {
    page([openprovider], false);
    expect(await screen.findByText("€45.50")).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("knows each kind that the interface has", () => {
    const kinds = Object.values(RegistrarKind).filter((k) => typeof k === "number" && k > 0);
    expect(registrars.map((r) => r.kind).sort()).toEqual(kinds.sort());
    for (const r of registrars) expect(registrarInfo(r.kind)).toBe(r);
  });
});
