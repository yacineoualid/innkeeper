// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  DisputeState,
  GatewayService,
  type GiveBackRequest,
  MoneySchema,
  PaymentService,
  ReadGatewayMoneyResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { GatewayMoney } from "./GatewayMoney.tsx";
import { GiveBackForm } from "./GiveBackForm.tsx";

const euro = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });
const at = timestampFromMs(Date.UTC(2027, 0, 5));

type Fields = Omit<
  MessageInitShape<typeof ReadGatewayMoneyResponseSchema>,
  "$typeName" | "$unknown"
>;

function money(more: Fields = {}) {
  let asked = 0;
  const transport = createRouterTransport(({ service }) => {
    service(GatewayService, {
      readGatewayMoney: () =>
        create(ReadGatewayMoneyResponseSchema, {
          balances: [{ has: euro(9825n), books: euro(9825n) }],
          askedAt: at,
          ...more,
        }),
      askGateway: () => {
        asked++;
        throw new ConnectError("Stripe does not answer now", Code.Unavailable);
      },
    });
  });
  return { transport, asked: () => asked };
}

describe("GatewayMoney", () => {
  it("shows what Stripe has, and what a payout is made of", async () => {
    const { transport, asked } = money({
      payouts: [
        {
          payoutId: "po_1",
          amount: euro(2960n),
          arrivesOn: at,
          partsKnown: true,
          fits: true,
          payments: euro(3190n),
          refunds: euro(0n),
          fees: euro(-230n),
          inBank: true,
        },
        { payoutId: "po_2", amount: euro(100n), arrivesOn: at, failed: true },
        { payoutId: "po_3", amount: euro(100n), arrivesOn: at, partsKnown: true, fits: false },
      ],
    });
    const { container } = renderWithApi(<GatewayMoney canManage connected />, transport);
    expect(await screen.findByText("€98.25")).toBeInTheDocument();
    expect(screen.getByText("Payments €31.90 · Fees -€2.30")).toBeInTheDocument();
    expect(screen.getByText("In your bank's file")).toBeInTheDocument();
    expect(screen.getByText("Your bank did not take it")).toBeInTheDocument();
    expect(screen.getAllByText(/are not the sum of it/)).toHaveLength(1);
    expect(screen.queryByText("Your books have another sum")).not.toBeInTheDocument();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Ask Stripe now" }));
    expect(await screen.findByText(/does not answer now/)).toBeInTheDocument();
    expect(asked()).toBe(1);
  });

  it("says so if the books have another sum, but not while something waits", async () => {
    const balances = [{ has: euro(500n), books: euro(400n) }];
    const { unmount } = renderWithApi(
      <GatewayMoney canManage={false} connected />,
      money({ balances }).transport,
    );
    expect(await screen.findByText("Your books have another sum")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Ask Stripe now" })).not.toBeInTheDocument();
    unmount();
    renderWithApi(<GatewayMoney canManage connected />, money({ balances, waiting: 1 }).transport);
    expect(
      await screen.findByText(/1 entry of Stripe's statement is not in your books yet/),
    ).toBeInTheDocument();
    expect(screen.queryByText("Your books have another sum")).not.toBeInTheDocument();
  });

  it("can be asked for before Innkeeper asked by itself, and is not there while one tries", async () => {
    const { transport } = money({ askedAt: undefined, balances: [] });
    const { unmount } = renderWithApi(<GatewayMoney canManage connected />, transport);
    expect(await screen.findByText(/has not asked yet/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Ask Stripe now" })).toBeInTheDocument();
    unmount();
    const { container } = renderWithApi(
      <GatewayMoney canManage connected={false} />,
      money({ askedAt: undefined, balances: [] }).transport,
    );
    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });

  it("lists what people took back, and until when one can answer", async () => {
    const { transport } = money({
      disputes: [
        {
          disputeId: "du_1",
          paymentId: "pi_1",
          customerId: "c1",
          customerName: "Annas Bakery",
          invoiceId: "i1",
          invoiceNumber: "INV-1",
          amount: euro(1190n),
          reason: "product_not_received",
          state: DisputeState.OPEN,
          answerBy: at,
          openedAt: at,
        },
      ],
    });
    const { container } = renderWithApi(<GatewayMoney canManage connected />, transport);
    const list = await screen.findByRole("list", { name: "Taken back through a bank" });
    expect(within(list).getByRole("link", { name: "Annas Bakery, INV-1" })).toBeInTheDocument();
    expect(within(list).getByText(/Product not received\./)).toBeInTheDocument();
    expect(within(list).getByRole("link", { name: "at Stripe" })).toHaveAttribute(
      "href",
      "https://dashboard.stripe.com/payments/pi_1",
    );
    await expectAccessible(container);
  });
});

describe("GiveBackForm", () => {
  function server(answer: () => { later: boolean }, payments = [paid]) {
    const sent: GiveBackRequest[] = [];
    const transport = createRouterTransport(({ service }) => {
      service(PaymentService, {
        listGiveBacks: () => ({ payments }),
        giveBack: (req) => {
          sent.push(req);
          return answer();
        },
      });
    });
    const onDone = vi.fn(async () => {});
    const view = renderWithApi(
      <GiveBackForm
        customerId="c1"
        credit={create(MoneySchema, euro(700n))}
        onDone={onDone}
        onCancel={() => {}}
      />,
      transport,
    );
    return { sent, onDone, ...view };
  }
  const paid = {
    id: "p1",
    paidAt: at,
    invoiceNumber: "INV-1",
    amount: euro(1190n),
    left: euro(500n),
    way: { kind: "card", brand: "visa", last4: "4242" },
  };
  const send = () => fireEvent.click(screen.getByRole("button", { name: "Give it back" }));

  it("gives back to the card, up to what is left of the payment", async () => {
    const { sent, onDone, container } = server(() => ({ later: false }));
    expect(await screen.findByLabelText("Amount in EUR")).toHaveValue("5.00");
    expect(
      screen.getByRole("option", {
        name: /Back to their Visa card ending in 4242: €5\.00 of INV-1/,
      }),
    ).toBeInTheDocument();
    await expectAccessible(container);
    send();
    await waitFor(() => expect(onDone).toHaveBeenCalled());
    expect(sent).toHaveLength(1);
    expect(sent[0]).toMatchObject({ customerId: "c1", paymentId: "p1", amount: { units: 500n } });
    fireEvent.change(screen.getByLabelText("Where the money goes"), { target: { value: "self" } });
    expect(screen.getByRole("form", { name: "Pay credit out" })).toBeInTheDocument();
  });

  it("asks with another key after a refusal, and says if there was no answer", async () => {
    let n = 0;
    const { sent, onDone } = server(() => {
      if (n++ === 0) throw new ConnectError("nothing was given back", Code.FailedPrecondition);
      return { later: true };
    });
    await screen.findByLabelText("Amount in EUR");
    send();
    expect(await screen.findByText(/nothing was given back/i)).toBeInTheDocument();
    send();
    expect(await screen.findByText("Stripe did not answer")).toBeInTheDocument();
    expect(sent[0]?.key).not.toBe(sent[1]?.key);
    expect(onDone).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onDone).toHaveBeenCalled();
  });

  it("is the form for doing it by hand if nothing came online", async () => {
    server(() => ({ later: false }), []);
    expect(await screen.findByRole("form", { name: "Pay credit out" })).toBeInTheDocument();
    expect(screen.queryByLabelText("Where the money goes")).not.toBeInTheDocument();
  });
});
