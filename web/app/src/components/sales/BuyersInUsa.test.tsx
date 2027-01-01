// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  GatewayService,
  ReadGatewayResponseSchema,
  ReadTaxesResponseSchema,
  TaxService,
  TaxStatus,
} from "@innkeeper/api";
import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { TaxesPage } from "./TaxesPage.tsx";

type Fields = Omit<MessageInitShape<typeof ReadGatewayResponseSchema>, "$typeName" | "$unknown">;

function server(first: Fields, refuses = "") {
  let now = first;
  return createRouterTransport(({ service }) => {
    service(TaxService, {
      readTaxes: () =>
        create(ReadTaxesResponseSchema, {
          country: "US",
          settings: { status: TaxStatus.REGISTERED, updatedAt: { seconds: 1_800_000_000n } },
        }),
    });
    service(GatewayService, {
      readGateway: () => create(ReadGatewayResponseSchema, now),
      setUsTaxes: (req) => {
        if (refuses) throw new ConnectError(refuses, Code.FailedPrecondition);
        now = {
          gateway: { real: true, saysUsTaxes: req.on, usStates: req.on ? ["NY", "TX"] : [] },
        };
        return {};
      },
    });
  });
}
const open = async () =>
  fireEvent.click(await screen.findByRole("button", { name: "Change… Buyers in the USA" }));

describe("buyers in the USA", () => {
  it("have Stripe say their taxes, and that can be turned off again", async () => {
    const { container } = renderWithApi(
      <TaxesPage canManage />,
      server({ gateway: { real: true } }),
    );
    expect(await screen.findByText("They pay no tax, unless you enter a rate")).toBeVisible();
    await open();
    expect(await screen.findByText(/half a dollar for each bill/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Have Stripe say the taxes" }));
    expect(await screen.findByText("Stripe says what each of them pays")).toBeVisible();
    expect(screen.getByText(/You are registered in NY, TX\./)).toBeVisible();
    await open();
    fireEvent.click(await screen.findByRole("button", { name: "Turn it off" }));
    expect(await screen.findByText("They pay no tax, unless you enter a rate")).toBeVisible();
  });

  it("say what is missing at Stripe", async () => {
    renderWithApi(
      <TaxesPage canManage />,
      server({ gateway: { real: true } }, "Stripe Tax is not set up yet"),
    );
    await open();
    fireEvent.click(await screen.findByRole("button", { name: "Have Stripe say the taxes" }));
    expect(await screen.findByText(/is not set up yet/i)).toBeVisible();
  });

  it("need Stripe first, and nobody changes it who may only read", async () => {
    const { unmount } = renderWithApi(<TaxesPage canManage />, server({}));
    await open();
    expect(await screen.findByRole("link", { name: "Ways to pay" })).toBeVisible();
    expect(screen.queryByRole("button", { name: "Have Stripe say the taxes" })).toBeNull();
    unmount();
    renderWithApi(
      <TaxesPage canManage={false} />,
      server({
        gateway: { saysUsTaxes: true },
        missingReports: [
          { invoiceId: "i1", invoiceNumber: "INV-1", customerId: "c1", problem: "It said no." },
          { invoiceId: "i2", invoiceNumber: "CN-1", problem: "It said no." },
        ],
      }),
    );
    expect(await screen.findByText(/registered in no state there yet/)).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Change/ })).toBeNull();
    expect(screen.getByRole("link", { name: "INV-1" })).toBeVisible();
    expect(screen.getByText(/CN-1: It said no\./)).toBeVisible();
  });
});
