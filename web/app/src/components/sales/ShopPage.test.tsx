// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  ListOrdersResponseSchema,
  NeedKind,
  OrderMoney,
  OrderService,
  OrderState,
  ReadShopResponseSchema,
  type RefuseOrderRequest,
  ShopLooks,
  type Unwelcome,
  UnwelcomeKind,
  UnwelcomeSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { needAbout } from "../../lib/shop.ts";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { ShopPage } from "./ShopPage.tsx";

vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({
    to,
    params,
    children,
  }: {
    to: string;
    params?: Record<string, string>;
    children: React.ReactNode;
  }) => (
    <a
      href={to
        .replace("{-$section}", params?.section ?? "")
        .replace(/\$(\w+)/g, (_, name) => params?.[name] ?? "")}
    >
      {children}
    </a>
  ),
}));

/** A shop as the control plane has it, which keeps what is set. */
function show(
  shop: MessageInitShape<typeof ReadShopResponseSchema>,
  orders: MessageInitShape<typeof ListOrdersResponseSchema> = {},
  canManage = true,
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
  const page = renderWithApi(
    <ShopPage canManage={canManage} />,
    createRouterTransport(({ service }) => {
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
    }),
  );
  return { ...page, now, refuse, calls, unwelcome };
}

it("lists what is missing, what is there, and what is only advice", async () => {
  const { container } = show({
    needs: [
      { kind: NeedKind.SELLER, met: true },
      { kind: NeedKind.PRODUCT, missing: "No hosting is on sale." },
      { kind: NeedKind.PRIVACY, missing: "You have no text for this yet." },
      { kind: NeedKind.BACKUPS, advice: true, missing: "Nothing is backed up." },
    ],
  });
  const must = within(await screen.findByRole("list", { name: "What a shop needs" }));
  expect(screen.getByText(/2 things are missing before it can open/)).toBeVisible();
  const [seller, product, privacy] = must.getAllByRole("listitem");
  expect(seller).toHaveTextContent(/Who sells.*Done$/);
  expect(product).toHaveTextContent(/No hosting is on sale\. Products.*Missing$/);
  expect(must.getByRole("link", { name: "Products" })).toHaveAttribute("href", "/console/sales/");
  expect(privacy).toHaveTextContent("Privacy notice");
  expect(must.getByRole("link", { name: "Terms" })).toHaveAttribute("href", "/console/sales/terms");
  const better = within(screen.getByRole("list", { name: "Better with it" }));
  expect(better.getByRole("listitem")).toHaveTextContent(
    /Nothing is backed up\. Settings.*Not yet$/,
  );
  await expectAccessible(container);
});

it("says when all is there", async () => {
  show({ ready: true, needs: [{ kind: NeedKind.SELLER, met: true }] });
  expect(await screen.findByText(/All is there that it needs\.$/)).toBeVisible();
  expect(screen.queryByRole("list", { name: "Better with it" })).toBeNull();
  // Without orders, there is nothing about them.
  expect(screen.queryByRole("heading", { name: "Orders" })).toBeNull();
});

it("opens and closes, and waits for the money of debits", async () => {
  const s = show({ ready: true });
  const open = await screen.findByRole("button", { name: "Open the shop" });
  expect(screen.getByRole("link", { name: "https://panel.example.com/store" })).toBeVisible();
  expect(screen.getByText(/you can try it out there/)).toBeVisible();
  fireEvent.click(screen.getByRole("switch", { name: "Wait for the money of direct debits" }));
  await waitFor(() => expect(s.now.settings).toMatchObject({ open: false, waitForDebits: true }));
  fireEvent.click(open);
  const close = await screen.findByRole("button", { name: "Close the shop" });
  expect(s.now.settings).toMatchObject({ open: true, waitForDebits: true });
  expect(screen.getByText("It is open: everybody can order.")).toBeVisible();
  expect(screen.queryByText(/you can try it out there/)).toBeNull();
  s.refuse.set = new ConnectError("it broke", Code.Internal);
  fireEvent.click(close);
  expect(await screen.findByText("It broke.")).toBeVisible();
  s.refuse.set = undefined;
  fireEvent.click(close);
  expect(await screen.findByRole("button", { name: "Open the shop" })).toBeVisible();
});

it("does not open while something is missing, and says so if something goes missing", async () => {
  const closed = show({ needs: [{ kind: NeedKind.PRODUCT, missing: "No hosting is on sale." }] });
  expect(await screen.findByRole("button", { name: "Open the shop" })).toBeDisabled();
  closed.unmount();
  show({ settings: { open: true }, needs: [{ kind: NeedKind.PRODUCT, missing: "None." }] });
  expect(await screen.findByText(/^It is open, and something is missing by now/)).toBeVisible();
  // Closing it always works.
  expect(screen.getByRole("button", { name: "Close the shop" })).toBeEnabled();
});

it("leaves the shop alone for those who only read", async () => {
  show({ ready: true, settings: { open: true } }, {}, false);
  expect(await screen.findByText("It is open: everybody can order.")).toBeVisible();
  expect(screen.queryByRole("button")).toBeNull();
  expect(screen.queryByRole("switch")).toBeNull();
});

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
  const list = within(await screen.findByRole("list", { name: "Orders" }));
  const [paid, open, odd] = list.getAllByRole("listitem");
  expect(paid).toHaveTextContent(
    "Small hosting · Anna MüllerB7K2-9QXM · €15.50, with HALF, with the domain tulips.de, without real money · INV-0001Its site is not there yet: the disk is fullAccepted",
  );
  expect(list.getByRole("link", { name: "Anna Müller" })).toHaveAttribute(
    "href",
    "/console/customers/c1",
  );
  expect(list.getByRole("link", { name: "INV-0001" })).toHaveAttribute(
    "href",
    "/console/bills/c1/i1",
  );
  expect(open).toHaveTextContent(/Your card was declined\.Not paid$/);
  expect(odd).toHaveTextContent(/Bert.*Stripe took another sum\.Look at it$/);
  await expectAccessible(container);
});

it("shows the words of a need that it does not know", async () => {
  show({ needs: [{ kind: 99 as NeedKind, missing: "The moon is not full." }] });
  expect(await screen.findByText("The moon is not full.")).toBeVisible();
  expect(screen.getByText(/One thing is missing/)).toBeVisible();
});

it("says why it cannot say anything", async () => {
  renderWithApi(
    <ShopPage canManage />,
    createRouterTransport(({ service }) => {
      service(OrderService, {
        readShop: () => {
          throw new ConnectError("nothing is sold here", Code.FailedPrecondition);
        },
      });
    }),
  );
  expect(await screen.findByText("Nothing is sold here.")).toBeVisible();
});

it("has a name for every need", () => {
  const kinds = Object.values(NeedKind).filter((k) => typeof k === "number" && k > 0);
  expect(kinds.length).toBeGreaterThan(10);
  for (const kind of kinds) expect(needAbout({ kind } as never)?.label).toBeTruthy();
});

const strange = {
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

it("has the staff accept an order that waits, with all that is strange about it", async () => {
  const s = show({ ready: true, lookedAt: 3, lookedAtAccepted: 1 }, { orders: [strange] });
  const waiting = await screen.findByRole("list", { name: "Orders that wait for you" });
  expect(waiting).toHaveTextContent("mallory@example.com, Nowhere 1, 80331 München, Germany");
  expect(waiting).toHaveTextContent("For paypal-help.example");
  expect(waiting).toHaveTextContent("Registers paypal-help.de");
  expect(waiting).toHaveTextContent("Stripe takes this payment for more dangerous than usual.");
  expect(waiting).toHaveTextContent(/the money goes back by itself on January 3, 2027/);
  // It is not among the others, too.
  expect(screen.queryByRole("list", { name: "Orders" })).toBeNull();
  expect(screen.getByText("In the last 90 days, 3 waited, and one was accepted.")).toBeVisible();
  await expectAccessible(s.container);
  fireEvent.click(screen.getByRole("button", { name: "Accept the order B7K2-9QXM" }));
  expect(await screen.findByText(/^The order B7K2-9QXM is accepted/)).toBeVisible();
  expect(s.calls.accepted).toEqual(["o1"]);
  await waitFor(() =>
    expect(screen.queryByRole("list", { name: "Orders that wait for you" })).toBeNull(),
  );
});

it("refuses one, and takes nothing from them any more", async () => {
  const s = show({ ready: true }, { orders: [strange] });
  fireEvent.click(await screen.findByRole("button", { name: "Refuse… the order B7K2-9QXM" }));
  const form = within(screen.getByRole("form", { name: "Refuse the order B7K2-9QXM" }));
  await expectAccessible(s.container);
  expect(form.queryByRole("checkbox", { name: "from this internet connection" })).toBeNull();
  fireEvent.click(form.getByRole("checkbox", { name: "with this email address" }));
  fireEvent.click(form.getByRole("checkbox", { name: "with this card" }));
  fireEvent.click(form.getByRole("checkbox", { name: "with this email address" }));
  fireEvent.change(form.getByLabelText("Why"), { target: { value: "A stolen card" } });
  // Somebody else was faster.
  s.refuse.decide = new ConnectError("this order does not wait any more", Code.FailedPrecondition);
  fireEvent.click(form.getByRole("button", { name: "Refuse it, and give the money back" }));
  expect(await screen.findByText("This order does not wait any more.")).toBeVisible();
  s.refuse.decide = undefined;
  s.calls.later = true;
  fireEvent.click(form.getByRole("button", { name: "Refuse it, and give the money back" }));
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

it("says which first orders wait", async () => {
  const s = show({ ready: true, settings: { open: true, waitForDebits: true } });
  const which = await screen.findByLabelText("Which first orders wait for you");
  expect(which).toHaveValue(String(ShopLooks.SIGNS));
  fireEvent.change(which, { target: { value: String(ShopLooks.ALL) } });
  await waitFor(() => expect(s.now.settings).toMatchObject({ looks: ShopLooks.ALL }));
  // What else is set stays as it is.
  expect(s.now.settings).toMatchObject({ open: true, waitForDebits: true });
  await waitFor(() => expect(which).toHaveValue(String(ShopLooks.ALL)));
});

it("keeps a list of those from whom nothing is taken", async () => {
  const s = show({ ready: true });
  expect(await screen.findByText(/^Nobody is on the list/)).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Add somebody…" }));
  const form = within(
    screen.getByRole("form", { name: "Add somebody from whom you take nothing" }),
  );
  fireEvent.change(form.getByLabelText("What you know of them"), {
    target: { value: String(UnwelcomeKind.NETWORK) },
  });
  fireEvent.change(form.getByLabelText("Address or network on the internet"), {
    target: { value: "203.0.113.0/24" },
  });
  fireEvent.change(form.getByLabelText("Why"), { target: { value: "Spam" } });
  await expectAccessible(s.container);
  s.refuse.add = new ConnectError("this network is so large", Code.InvalidArgument);
  fireEvent.click(form.getByRole("button", { name: "Add" }));
  expect(await screen.findByText("This network is so large.")).toBeVisible();
  s.refuse.add = undefined;
  fireEvent.click(form.getByRole("button", { name: "Add" }));
  const list = await screen.findByRole("list", { name: "From whom you take nothing" });
  expect(list).toHaveTextContent(
    "203.0.113.0/24Address or network on the internet · until December 27, 2027Spam",
  );
  fireEvent.click(within(list).getByRole("button", { name: "Take off 203.0.113.0/24" }));
  expect(await screen.findByText(/^Nobody is on the list/)).toBeVisible();
});

it("names a card by its order", async () => {
  const s = show({ ready: true });
  s.unwelcome.push(
    create(UnwelcomeSchema, {
      id: "c",
      kind: UnwelcomeKind.CARD,
      value: "Xt5EWLLDS7FJjR1c",
      orderNumber: "B7K2-9QXM",
    }),
  );
  const list = await screen.findByRole("list", { name: "From whom you take nothing" });
  expect(list).toHaveTextContent("The card of the order B7K2-9QXMfor good");
  expect(list).not.toHaveTextContent("Xt5E");
});
