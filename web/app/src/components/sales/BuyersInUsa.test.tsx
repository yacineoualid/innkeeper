// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { GatewayService, ReadGatewayResponseSchema } from "@innkeeper/api";
import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { BuyersInUsa } from "./BuyersInUsa.tsx";

type Fields = Omit<MessageInitShape<typeof ReadGatewayResponseSchema>, "$typeName" | "$unknown">;

function server(first: Fields, refuses = "") {
  let now = first;
  return createRouterTransport(({ service }) => {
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

describe("BuyersInUsa", () => {
  it("has Stripe say the taxes, and turns that off again", async () => {
    const { container } = renderWithApi(
      <BuyersInUsa canManage />,
      server({ gateway: { real: true } }),
    );
    expect(await screen.findByText(/half a dollar for each bill/)).toBeInTheDocument();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Have Stripe say the taxes" }));
    expect(await screen.findByText(/You are registered in NY, TX\./)).toBeInTheDocument();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Turn it off" }));
    expect(
      await screen.findByRole("button", { name: "Have Stripe say the taxes" }),
    ).toBeInTheDocument();
  });

  it("says what is missing at Stripe", async () => {
    renderWithApi(
      <BuyersInUsa canManage />,
      server({ gateway: { real: true } }, "Stripe Tax is not set up yet"),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Have Stripe say the taxes" }));
    expect(await screen.findByText(/is not set up yet/i)).toBeInTheDocument();
  });

  it("asks for Stripe first, and lets nobody change it who may only read", async () => {
    const { unmount } = renderWithApi(<BuyersInUsa canManage />, server({}));
    expect(await screen.findByRole("link", { name: "Ways to pay" })).toBeInTheDocument();
    unmount();
    renderWithApi(
      <BuyersInUsa canManage={false} />,
      server({
        gateway: { saysUsTaxes: true },
        missingReports: [
          { invoiceId: "i1", invoiceNumber: "INV-1", customerId: "c1", problem: "It said no." },
          { invoiceId: "i2", invoiceNumber: "CN-1", problem: "It said no." },
        ],
      }),
    );
    expect(await screen.findByText(/registered in no state there yet/)).toBeInTheDocument();
    expect(screen.getByText(/only the customer who tries it/)).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "INV-1" })).toBeInTheDocument();
    expect(screen.getByText(/CN-1: It said no\./)).toBeInTheDocument();
  });
});
