// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  ListOrdersResponseSchema,
  NeedKind,
  OrderService,
  OrderState,
  ReadShopResponseSchema,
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
  const refuse: { set?: ConnectError } = {};
  const page = renderWithApi(
    <ShopPage canManage={canManage} />,
    createRouterTransport(({ service }) => {
      service(OrderService, {
        readShop: () => now,
        listOrders: () => create(ListOrdersResponseSchema, orders),
        setShop: (r) => {
          if (refuse.set) throw refuse.set;
          now.settings = r.settings;
          return {};
        },
      });
    }),
  );
  return { ...page, now, refuse };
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
    "Small hosting · Anna MüllerB7K2-9QXM · €15.50, with HALF, without real money · INV-0001Its site is not there yet: the disk is fullAccepted",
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
