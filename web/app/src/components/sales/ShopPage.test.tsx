// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type ListOrdersResponseSchema,
  NeedKind,
  OrderService,
  type ReadShopResponseSchema,
  ShopLooks,
  UnwelcomeKind,
  UnwelcomeSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { needAbout } from "../../lib/shop.ts";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { ShopPage } from "./ShopPage.tsx";
import { aShop, strange } from "./shop-test-utils.ts";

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

/** The page of a shop as the control plane has it, which keeps what is set. */
const show = (
  shop: MessageInitShape<typeof ReadShopResponseSchema>,
  orders: MessageInitShape<typeof ListOrdersResponseSchema> = {},
  canManage = true,
) => {
  const { transport, ...server } = aShop(shop, orders);
  return { ...server, ...renderWithApi(<ShopPage canManage={canManage} />, transport) };
};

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
  expect(screen.getByText(/Two things are missing before it can open/)).toBeVisible();
  const [seller, product, privacy] = must.getAllByRole("listitem");
  expect(seller).toHaveTextContent(/Who sells/);
  expect(product).toHaveTextContent(/Something to sell.*No hosting is on sale\.Products$/);
  expect(must.getByRole("link", { name: "Products" })).toHaveAttribute("href", "/console/sales/");
  expect(privacy).toHaveTextContent("Privacy notice");
  expect(must.getByRole("link", { name: "Terms" })).toHaveAttribute("href", "/console/sales/terms");
  const better = within(screen.getByRole("list", { name: "Better with it" }));
  expect(better.getByRole("listitem")).toHaveTextContent(/Nothing is backed up\.Settings$/);
  await expectAccessible(container);
});

it("says when all is there", async () => {
  show({ ready: true, needs: [{ kind: NeedKind.SELLER, met: true }] });
  expect(await screen.findByText(/^All is there that it needs\./)).toBeVisible();
  // So nobody has to read the list.
  expect(screen.getByText("Who sells")).not.toBeVisible();
  fireEvent.click(screen.getByText("All of it is there. Show it"));
  expect(screen.getByText("Who sells")).toBeVisible();
  expect(screen.queryByRole("list", { name: "Better with it" })).toBeNull();
});

it("opens and closes, and waits for the money of debits", async () => {
  const s = show({ ready: true });
  const button = (name: string) => screen.findByRole("button", { name });
  const openIt = await button("Open the shop…");
  expect(screen.getByRole("link", { name: "https://panel.example.com/store" })).toBeVisible();
  expect(screen.getByText(/You can try it out at/)).toBeVisible();
  fireEvent.click(screen.getByRole("switch", { name: "Wait for the money of direct debits" }));
  await waitFor(() => expect(s.now.settings).toMatchObject({ open: false, waitForDebits: true }));
  expect(await screen.findByText("An order counts once the money is there")).toBeVisible();
  fireEvent.click(openIt);
  // It asks before everybody can order.
  expect(await screen.findByText(/^Everybody on the Internet can order then/)).toBeVisible();
  await expectAccessible(s.container);
  fireEvent.click(await button("Open the shop"));
  fireEvent.click(await button("Close the shop…"));
  expect(s.now.settings).toMatchObject({ open: true, waitForDebits: true });
  expect(screen.getByText(/^Everybody can order at/)).toBeInTheDocument();
  expect(screen.queryByText(/You can try it out/)).toBeNull();
  s.refuse.set = new ConnectError("it broke", Code.Internal);
  const close = await button("Close the shop");
  fireEvent.click(close);
  expect(await screen.findByText("It broke.")).toBeVisible();
  s.refuse.set = undefined;
  fireEvent.click(close);
  expect(await button("Open the shop…")).toBeVisible();
});

it("does not open while something is missing, and says so if something goes missing", async () => {
  const closed = show({ needs: [{ kind: NeedKind.PRODUCT, missing: "No hosting is on sale." }] });
  expect(await screen.findByRole("button", { name: "Open the shop…" })).toBeDisabled();
  closed.unmount();
  show({ settings: { open: true }, needs: [{ kind: NeedKind.PRODUCT, missing: "None." }] });
  expect(await screen.findByText(/^It is open, and something is missing by now/)).toBeVisible();
  // Closing it always works.
  expect(screen.getByRole("button", { name: "Close the shop…" })).toBeEnabled();
});

it("leaves the shop alone for those who only read", async () => {
  show({ ready: true, settings: { open: true } }, {}, false);
  expect(await screen.findByText(/^Everybody can order at/)).toBeVisible();
  expect(screen.queryByRole("button")).toBeNull();
  expect(screen.queryByRole("switch")).toBeNull();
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

it("says which first orders wait, and how many did", async () => {
  const s = show({
    ready: true,
    settings: { open: true, waitForDebits: true },
    lookedAt: 3,
    lookedAtAccepted: 1,
  });
  expect(await screen.findByText("Those with something strange about them")).toBeVisible();
  expect(screen.getByText(/In the last 90 days, 3 waited, and one was accepted\./)).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Change… Which first orders wait for you" }));
  const form = within(await screen.findByRole("form", { name: "Which first orders wait for you" }));
  expect(
    form.getByRole("radio", { name: "Those with something strange about them" }),
  ).toBeChecked();
  fireEvent.click(form.getByRole("radio", { name: "All of them" }));
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(s.now.settings).toMatchObject({ looks: ShopLooks.ALL }));
  // What else is set stays as it is.
  expect(s.now.settings).toMatchObject({ open: true, waitForDebits: true });
  expect(await screen.findByText("All of them")).toBeVisible();
  expect(screen.queryByRole("form")).toBeNull();
});

it("leads to the orders that wait, as it was here that one decided about them", async () => {
  show({ ready: true }, { orders: [strange] });
  expect(await screen.findByText("An order waits for your word")).toBeVisible();
  expect(screen.getByRole("link", { name: "To the orders" })).toHaveAttribute(
    "href",
    "/console/sales/orders",
  );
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
