// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  type ListOrdersResponseSchema,
  NeedKind,
  OrderMoney,
  OrderState,
  type ReadShopResponseSchema,
  UnwelcomeKind,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { OrdersPage } from "./OrdersPage.tsx";
import { aShop, strange } from "./shop-test-utils.ts";

const show = (
  shop: MessageInitShape<typeof ReadShopResponseSchema>,
  orders: MessageInitShape<typeof ListOrdersResponseSchema> = {},
  canManage = true,
) => {
  const { transport, ...server } = aShop(shop, orders);
  return { ...server, ...renderWithApi(<OrdersPage canManage={canManage} />, transport) };
};

it("lists the orders, with the customer and the bill of each", async () => {
  const gross = { units: 1550n, currency: "EUR", decimals: 2 };
  const { container } = show(
    { ready: true },
    {
      orders: [
        {
          id: "o1",
          number: "B7K2-9QXM",
          state: OrderState.ACCEPTED,
          productName: "Small hosting",
          name: "Anna Müller",
          customerId: "c1",
          invoiceId: "i1",
          invoiceNumber: "INV-0001",
          gross,
          voucher: "HALF",
          registers: "tulips.de",
          trial: true,
          siteWaits: true,
          siteProblem: "the disk is full",
        },
        {
          id: "o2",
          number: "C8K2-9QXM",
          state: OrderState.OPEN,
          productName: "Small hosting",
          gross,
          refusal: "Your card was declined.",
        },
        {
          id: "o3",
          number: "D9K2-9QXM",
          state: OrderState.ODD,
          productName: "Big hosting",
          name: "Bert",
          gross,
          problem: "Stripe took another sum.",
        },
      ],
    },
  );
  const list = within(await screen.findByRole("table", { name: "Orders" }));
  const [, paid, open, odd] = list.getAllByRole("row");
  for (const text of [
    "Small hosting",
    "Accepted",
    "B7K2-9QXM, with HALF, with the domain tulips.de, without real money · INV-0001",
    "Its site is not there yet: the disk is full",
    "€15.50",
  ]) {
    expect(paid).toHaveTextContent(text);
  }
  expect(list.getByRole("link", { name: "Anna Müller" })).toHaveAttribute(
    "href",
    "/console/customers/c1",
  );
  expect(list.getByRole("link", { name: "INV-0001" })).toHaveAttribute(
    "href",
    "/console/bills/c1/i1",
  );
  expect(open).toHaveTextContent(/Your card was declined\..*Not paid/);
  expect(odd).toHaveTextContent(/Stripe took another sum\..*Bert.*Look at it/);
  await expectAccessible(container);
});

it("has the staff accept an order that waits, with all that is strange about it", async () => {
  const s = show({ ready: true, lookedAt: 3, lookedAtAccepted: 1 }, { orders: [strange] });
  const waiting = await screen.findByRole("region", { name: "Needs you" });
  expect(waiting).toHaveTextContent("Mallory wants Small hosting");
  expect(waiting).toHaveTextContent("mallory@example.com, Nowhere 1, 80331 München, Germany");
  expect(waiting).toHaveTextContent("for paypal-help.example. It registers paypal-help.de.");
  expect(waiting).toHaveTextContent("Stripe takes this payment for more dangerous than usual.");
  expect(waiting).toHaveTextContent(/the money goes back by itself on January 3/);
  // It is not among the others, too.
  expect(screen.queryByRole("table", { name: "Orders" })).toBeNull();
  expect(screen.getByText("3 waited, 1 accepted")).toBeVisible();
  await expectAccessible(s.container);
  fireEvent.click(screen.getByRole("button", { name: "Accept it: B7K2-9QXM" }));
  expect(await screen.findByText(/^The order B7K2-9QXM is accepted/)).toBeVisible();
  expect(s.calls.accepted).toEqual(["o1"]);
  await waitFor(() => expect(screen.queryByRole("region", { name: "Needs you" })).toBeNull());
});

it("refuses one, and takes nothing from them any more", async () => {
  const s = show({ ready: true }, { orders: [strange] });
  fireEvent.click(await screen.findByRole("button", { name: "Refuse it… B7K2-9QXM" }));
  const form = within(screen.getByRole("form", { name: "Refuse the order B7K2-9QXM" }));
  await expectAccessible(s.container);
  expect(form.queryByRole("checkbox", { name: "from this internet connection" })).toBeNull();
  fireEvent.click(form.getByRole("checkbox", { name: "with this email address" }));
  fireEvent.click(form.getByRole("checkbox", { name: "with this card" }));
  fireEvent.click(form.getByRole("checkbox", { name: "with this email address" }));
  fireEvent.change(form.getByLabelText("Why"), { target: { value: "A stolen card" } });
  // Somebody else was faster.
  s.refuse.decide = new ConnectError("this order does not wait any more", Code.FailedPrecondition);
  fireEvent.click(screen.getByRole("button", { name: "Refuse it, and give the money back" }));
  expect(await screen.findByText("This order does not wait any more.")).toBeVisible();
  s.refuse.decide = undefined;
  s.calls.later = true;
  fireEvent.click(screen.getByRole("button", { name: "Refuse it, and give the money back" }));
  expect(await screen.findByText(/The money goes back as soon as it is here/)).toBeVisible();
  expect(s.calls.refused).toMatchObject([
    { id: "o1", reason: "A stolen card", unwelcome: [UnwelcomeKind.CARD] },
  ]);
});

it("leaves the decision to those who may take it", async () => {
  show({ ready: true }, { orders: [strange] }, false);
  expect(await screen.findByText("It is a prepaid card.")).toBeVisible();
  expect(screen.queryByRole("button")).toBeNull();
});

it("says what became of the money of a refused order", async () => {
  const refused = { ...strange, state: OrderState.REFUSED };
  show(
    { ready: true },
    {
      orders: [
        { ...refused, moneyBack: OrderMoney.DONE },
        { ...refused, id: "o2", moneyBack: OrderMoney.FAILED, moneyProblem: "charged back" },
      ],
    },
  );
  const [done, failed] = await screen.findAllByText(/^The money/);
  expect(done).toHaveTextContent("The money is on its way back.");
  expect(failed).toHaveTextContent("The money did not go back. Look at it at Stripe: charged back");
  expect(screen.getAllByText("Not accepted")).toHaveLength(2);
});

it("says how the shop is, and what it still needs", async () => {
  const needs = [
    { kind: NeedKind.SELLER, met: true },
    { kind: NeedKind.PRODUCT, missing: "No hosting is on sale." },
  ];
  const { container, unmount } = show({ needs });
  expect(await screen.findByText("No orders yet")).toBeVisible();
  expect(screen.getByText(/once your shop is open/)).toBeVisible();
  expect(screen.getByText("Closed")).toBeVisible();
  expect(screen.getByText("One thing is missing before it can open.")).toBeVisible();
  expect(screen.getByRole("link", { name: "Show what it needs" })).toHaveAttribute(
    "href",
    "/console/sales/shop",
  );
  await expectAccessible(container);
  unmount();
  show({ ready: true, settings: { open: true }, needs: needs.slice(0, 1) });
  expect(await screen.findByText("Open")).toBeVisible();
  expect(screen.queryByText("What a shop needs")).toBeNull();
});
