// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { NeedKind, OrderService, ReadShopResponseSchema } from "@innkeeper/api";
import { screen, within } from "@testing-library/react";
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
    params?: { section?: string };
    children: React.ReactNode;
  }) => <a href={to.replace("{-$section}", params?.section ?? "")}>{children}</a>,
}));

const show = (shop: MessageInitShape<typeof ReadShopResponseSchema>) =>
  renderWithApi(
    <ShopPage />,
    createRouterTransport(({ service }) => {
      service(OrderService, { readShop: () => create(ReadShopResponseSchema, shop) });
    }),
  );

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
  expect(screen.getByText(/^2 things are missing before a shop can open/)).toBeVisible();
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
  expect(await screen.findByText(/^All is there that a shop needs\./)).toBeVisible();
  expect(screen.queryByRole("list", { name: "Better with it" })).toBeNull();
});

it("shows the words of a need that it does not know", async () => {
  show({ needs: [{ kind: 99 as NeedKind, missing: "The moon is not full." }] });
  expect(await screen.findByText("The moon is not full.")).toBeVisible();
  expect(screen.getByText(/^One thing is missing/)).toBeVisible();
});

it("says why it cannot say anything", async () => {
  renderWithApi(
    <ShopPage />,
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
