// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { type ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  ListOrdersResponseSchema,
  OrderService,
  OrderState,
  ReadShopResponseSchema,
  type RefuseOrderRequest,
  type Unwelcome,
  UnwelcomeKind,
  UnwelcomeSchema,
} from "@innkeeper/api";

/** A shop as the control plane has it, which keeps what is set, and what was decided about its orders. */
export function aShop(
  shop: MessageInitShape<typeof ReadShopResponseSchema>,
  orders: MessageInitShape<typeof ListOrdersResponseSchema> = {},
) {
  const now = create(ReadShopResponseSchema, { url: "https://panel.example.com/store", ...shop });
  const refuse: { set?: ConnectError; decide?: ConnectError; add?: ConnectError } = {};
  const list = create(ListOrdersResponseSchema, orders);
  const unwelcome: Unwelcome[] = [];
  const calls = { accepted: [] as string[], refused: [] as RefuseOrderRequest[], later: false };
  const decided = (id: string) => {
    if (refuse.decide) throw refuse.decide;
    list.orders = list.orders.filter((o) => o.id !== id);
  };
  const transport = createRouterTransport(({ service }) => {
    service(OrderService, {
      readShop: () => now,
      listOrders: () => list,
      acceptOrder: (r) => {
        decided(r.id);
        calls.accepted.push(r.id);
        return {};
      },
      refuseOrder: (r) => {
        decided(r.id);
        calls.refused.push(r);
        return { later: calls.later };
      },
      listUnwelcome: () => ({ unwelcome }),
      addUnwelcome: (r) => {
        if (refuse.add) throw refuse.add;
        const u = create(UnwelcomeSchema, {
          id: `u${unwelcome.length}`,
          kind: r.kind,
          value: r.value,
          reason: r.reason,
          endsAt: r.forGood ? undefined : timestampFromDate(new Date("2027-12-27T12:00:00Z")),
        });
        unwelcome.push(u);
        return { unwelcome: u };
      },
      removeUnwelcome: (r) => {
        unwelcome.splice(
          unwelcome.findIndex((u) => u.id === r.id),
          1,
        );
        return {};
      },
      setShop: (r) => {
        if (refuse.set) throw refuse.set;
        now.settings = r.settings;
        return {};
      },
    });
  });
  return { transport, now, refuse, calls, unwelcome };
}

/** An order that waits for somebody. */
export const strange = {
  id: "o1",
  number: "B7K2-9QXM",
  state: OrderState.REVIEW,
  productName: "Small hosting",
  name: "Mallory",
  email: "mallory@example.com",
  address: "Nowhere 1, 80331 München, Germany",
  domain: "paypal-help.example",
  registers: "paypal-help.de",
  gross: { units: 1550n, currency: "EUR", decimals: 2 },
  signs: ["Stripe takes this payment for more dangerous than usual.", "It is a prepaid card."],
  reviewSince: timestampFromDate(new Date("2026-12-27T12:00:00Z")),
  reviewUntil: timestampFromDate(new Date("2027-01-03T12:00:00Z")),
  knownBy: [UnwelcomeKind.EMAIL, UnwelcomeKind.CARD],
};
