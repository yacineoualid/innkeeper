// SPDX-License-Identifier: AGPL-3.0-only

import { clone, create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  BankAccountSchema,
  type CreateProductRequest,
  CreateProductResponseSchema,
  LimitKind,
  ListCurrenciesResponseSchema,
  ListPlansResponseSchema,
  ListPricesResponseSchema,
  ListProductsResponseSchema,
  Period,
  PlanService,
  type Price,
  PriceChangeService,
  PriceSchema,
  type Product,
  ProductKind,
  ProductSchema,
  ProductService,
  ReadSellerResponseSchema,
  RemoveProductResponseSchema,
  type SaveSellerRequest,
  SaveSellerResponseSchema,
  SellerSchema,
  SellerService,
  type SetPricesRequest,
  SetPricesResponseSchema,
  Shelf,
  type StartPriceChangeRequest,
  type UpdateProductRequest,
  UpdateProductResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { SalesPage } from "./SalesPage.tsx";

const price = (
  id: string,
  units: bigint,
  currency: string,
  decimals: number,
  more: Partial<Pick<Price, "period" | "taxIncluded">> & {
    setup?: bigint;
    ended?: boolean;
    subscriptions?: number;
  } = {},
) =>
  create(PriceSchema, {
    id,
    period: more.period ?? Period.MONTH,
    amount: { units, currency, decimals },
    setup: more.setup ? { units: more.setup, currency, decimals } : undefined,
    taxIncluded: more.taxIncluded ?? true,
    createdAt: { seconds: 1_800_000_000n },
    endedAt: more.ended ? { seconds: 1_800_086_400n } : undefined,
    subscriptions: more.subscriptions,
  });

const small = create(ProductSchema, {
  id: "p1",
  kind: ProductKind.HOSTING,
  name: "Small hosting",
  description: "For one site.",
  shelf: Shelf.ON_SALE,
  planId: "plan1",
  planName: "Small",
  prices: [
    price("e1", 500n, "EUR", 2),
    price("j1", 800n, "JPY", 0, { period: Period.YEAR, taxIncluded: false, setup: 100n }),
  ],
});
const room = create(ProductSchema, {
  id: "p2",
  kind: ProductKind.EXTRA,
  name: "More room",
  shelf: Shelf.PREPARING,
  extras: [
    { kind: LimitKind.DISK_SPACE, most: 10n << 30n },
    { kind: LimitKind.PHP_REQUESTS, most: 5n },
  ],
});

type On = {
  create?: (r: CreateProductRequest) => void;
  update?: (r: UpdateProductRequest) => void;
  prices?: (r: SetPricesRequest) => void;
  raise?: (r: StartPriceChangeRequest) => void;
  remove?: (id: string) => void;
  seller?: (r: SaveSellerRequest) => void;
};

function show(
  section: string | undefined,
  {
    products = [small, room],
    canManage = true,
    sellerId = "s1",
    on = {},
  }: { products?: Product[]; canManage?: boolean; sellerId?: string; on?: On } = {},
) {
  let seller = create(SellerSchema, {
    id: sellerId,
    legalName: "Ada Hosting GmbH",
    address: { lines: ["Musterstraße 1", "10115 Berlin"], country: "DE" },
    currency: "EUR",
  });
  const transport = createRouterTransport(({ service }) => {
    service(ProductService, {
      listProducts: () => create(ListProductsResponseSchema, { products }),
      createProduct: (r) => {
        on.create?.(r);
        return create(CreateProductResponseSchema);
      },
      updateProduct: (r) => {
        on.update?.(r);
        return create(UpdateProductResponseSchema);
      },
      setPrices: (r) => {
        on.prices?.(r);
        return create(SetPricesResponseSchema);
      },
      listPrices: () =>
        create(ListPricesResponseSchema, {
          prices: [...small.prices, price("e0", 450n, "EUR", 2, { ended: true, subscriptions: 4 })],
        }),
      removeProduct: (r) => {
        on.remove?.(r.id);
        return create(RemoveProductResponseSchema);
      },
    });
    service(SellerService, {
      readSeller: () => create(ReadSellerResponseSchema, { seller }),
      // As the control plane: it has an ID from then on, and is tidied up.
      saveSeller: (r) => {
        on.seller?.(r);
        const number = r.seller?.bank?.number.replaceAll(" ", "");
        seller = clone(SellerSchema, r.seller ?? seller);
        seller.id = "s1";
        seller.updatedAt = timestampFromMs(1_800_000_000_000);
        seller.bank = number ? create(BankAccountSchema, { number }) : undefined;
        return create(SaveSellerResponseSchema, { seller });
      },
      listCurrencies: () =>
        create(ListCurrenciesResponseSchema, {
          currencies: [
            { code: "EUR", name: "Euro", decimals: 2 },
            { code: "JPY", name: "Yen", decimals: 0 },
          ],
        }),
    });
    service(PriceChangeService, {
      startPriceChange: (r) => {
        on.raise?.(r);
        return { asked: 2, told: 1, leftOut: 1 };
      },
    });
    service(PlanService, {
      listPlans: () =>
        create(ListPlansResponseSchema, { plans: [{ id: "plan1", name: "Small", limits: [] }] }),
    });
  });
  return renderWithApi(
    <StepUpProvider>
      <SalesPage section={section} canManage={canManage} />
    </StepUpProvider>,
    transport,
  );
}

const type = (scope: HTMLElement, label: string, value: string) =>
  fireEvent.change(within(scope).getByLabelText(label), { target: { value } });

describe("products", () => {
  it("shows what is sold, and what it costs in each currency", async () => {
    const { container } = show(undefined);
    const list = await screen.findByRole("list", { name: "Products" });
    const prices = within(list).getByRole("list", { name: "Prices of Small hosting" });
    expect(
      within(prices)
        .getAllByRole("listitem")
        .map((l) => l.textContent),
    ).toEqual(["€5.00 a month, with tax", "¥800 a year, and ¥100 at the beginning, plus tax"]);
    expect(within(list).getByText("Hosting with the plan Small")).toBeInTheDocument();
    expect(
      within(list).getByText(/^Extra: 10 GiB more disk space · 5 more PHP requests at once$/),
    ).toBeInTheDocument();
    expect(within(list).getByText("It has no price.")).toBeInTheDocument();
    expect(within(list).getByText("On sale")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("adds a hosting product with prices", async () => {
    const create = vi.fn();
    const { container } = show(undefined, { products: [], on: { create } });
    const form = await screen.findByRole("form", { name: "New product" });
    await within(form).findByRole("option", { name: "Small" });
    type(form, "Name", "Small hosting");
    type(form, "Plan", "plan1");
    const add = () => fireEvent.click(within(form).getByRole("button", { name: "Add a price" }));
    add();
    add();
    const [first, second] = [1, 2].map((n) =>
      within(form).getByRole("group", { name: `Price ${n}` }),
    ) as [HTMLElement, HTMLElement];
    // The seller's currency, and the next period.
    expect(within(first).getByLabelText("Currency")).toHaveValue("EUR");
    expect(within(second).getByLabelText("Paid")).toHaveValue(String(Period.YEAR));
    type(first, "Amount", "5,90");
    type(second, "Currency", "JPY");
    type(second, "Amount", "8.50");
    await expectAccessible(container);
    const save = () => fireEvent.click(within(form).getByRole("button", { name: "Add product" }));
    save();
    expect(await within(form).findByText(/^The price in JPY, each year: enter/)).toBeVisible();
    expect(create).not.toHaveBeenCalled();
    type(second, "Amount", "850");
    type(second, "Setup fee", "100");
    type(second, "Tax", "on");
    fireEvent.click(within(form).getByRole("radio", { name: "On sale" }));
    save();
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1));
    const r = create.mock.calls[0]?.[0] as CreateProductRequest;
    expect(r.kind).toBe(ProductKind.HOSTING);
    expect(r.details).toMatchObject({
      name: "Small hosting",
      planId: "plan1",
      shelf: Shelf.ON_SALE,
    });
    expect(
      r.prices.map((p) => [
        p.period,
        p.amount?.units,
        p.amount?.currency,
        p.amount?.decimals,
        p.setup?.units,
        p.taxIncluded,
      ]),
    ).toEqual([
      [Period.MONTH, 590n, "EUR", 2, undefined, true],
      [Period.YEAR, 850n, "JPY", 0, 100n, false],
    ]);
  });

  it("adds an extra, and says when nothing is in it", async () => {
    const create = vi.fn();
    show(undefined, { products: [], on: { create } });
    const form = await screen.findByRole("form", { name: "New product" });
    fireEvent.click(within(form).getByRole("radio", { name: "Extra" }));
    expect(within(form).queryByLabelText("Plan")).toBeNull();
    type(form, "Name", "More room");
    const save = () => fireEvent.click(within(form).getByRole("button", { name: "Add product" }));
    save();
    expect(await within(form).findByText("Say of what there is more, and how much.")).toBeVisible();
    type(form, "Disk space (GiB)", "2.5");
    type(form, "Of something else", String(LimitKind.SITES));
    type(form, "Sites", "3");
    save();
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1));
    const r = create.mock.calls[0]?.[0] as CreateProductRequest;
    expect(r.details?.planId).toBe("");
    expect(r.details?.extras.map((e) => [e.kind, e.most])).toEqual([
      [LimitKind.DISK_SPACE, 2_684_354_560n],
      [LimitKind.SITES, 3n],
    ]);
  });

  it("sets prices, and shows the earlier ones", async () => {
    const raise = vi.fn();
    const prices = vi.fn();
    show(undefined, { on: { raise, prices } });
    fireEvent.click(await screen.findByRole("button", { name: "Set the prices of Small hosting" }));
    const form = screen.getByRole("form", { name: "Prices of Small hosting" });
    await within(form).findAllByRole("option", { name: "EUR – Euro" });
    const first = within(form).getByRole("group", { name: "Price 1" });
    expect(within(first).getByLabelText("Amount")).toHaveValue("5.00");
    type(first, "Amount", "6");
    fireEvent.click(within(form).getByRole("button", { name: "Take price 2 away" }));
    expect(within(form).getByText(/Whoever has it keeps the price/)).toBeInTheDocument();
    fireEvent.click(within(form).getByRole("button", { name: "Save prices" }));
    await waitFor(() => expect(prices).toHaveBeenCalledTimes(1));
    const r = prices.mock.calls[0]?.[0] as SetPricesRequest;
    expect([r.productId, r.prices.length, r.prices[0]?.amount?.units]).toEqual(["p1", 1, 600n]);

    fireEvent.click(await screen.findByRole("button", { name: "Earlier prices of Small hosting" }));
    const old = await screen.findByRole("list", { name: "Earlier prices of Small hosting" });
    expect(within(old).getAllByRole("listitem")).toHaveLength(1);
    expect(old).toHaveTextContent("€4.50 a month, with tax");

    // For those who have it: first whom it is about, and then for good.
    fireEvent.click(within(old).getByRole("button", { name: /^Change it for them…/ }));
    const raising = within(within(old).getByRole("form"));
    fireEvent.change(raising.getByLabelText(/^For periods that begin/), {
      target: { value: "2027-03-01" },
    });
    fireEvent.click(raising.getByRole("radio", { name: /Tell them/ }));
    fireEvent.click(raising.getByRole("button", { name: "See whom it is about" }));
    expect(await raising.findByText(/2 are asked, 1 is told, 1 is left out/)).toBeVisible();
    expect(raise.mock.calls[0]?.[0]).toMatchObject({
      fromPriceId: "e0",
      preview: true,
      ask: false,
    });
    fireEvent.click(raising.getByRole("button", { name: "Write to them" }));
    expect(await screen.findByText(/They get an email\. What becomes of it/)).toBeVisible();
    expect(raise.mock.calls[1]?.[0]).toMatchObject({ preview: false });
  });

  it("changes and removes a product", async () => {
    const update = vi.fn();
    const remove = vi.fn();
    show(undefined, { on: { update, remove } });
    fireEvent.click(await screen.findByRole("button", { name: "Change Small hosting" }));
    const form = screen.getByRole("form", { name: "Change Small hosting" });
    expect(within(form).queryByRole("group", { name: "Prices" })).toBeNull();
    fireEvent.click(within(form).getByRole("radio", { name: "Retired" }));
    fireEvent.click(within(form).getByRole("button", { name: "Save product" }));
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1));
    expect(update.mock.calls[0]?.[0].details.shelf).toBe(Shelf.RETIRED);

    fireEvent.click(await screen.findByRole("button", { name: "Remove More room" }));
    const buttons = screen.getAllByRole("button", { name: "Remove More room" });
    fireEvent.click(buttons.at(-1) as HTMLElement);
    await waitFor(() => expect(remove).toHaveBeenCalledWith("p2"));
  });

  it("shows those who only read no way to change anything", async () => {
    show(undefined, { canManage: false });
    await screen.findByRole("list", { name: "Products" });
    expect(screen.queryByRole("form", { name: "New product" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Change Small hosting" })).toBeNull();
    expect(
      screen.getByRole("button", { name: "Earlier prices of Small hosting" }),
    ).toBeInTheDocument();
  });
});

describe("the seller", () => {
  it("begins with what the setup asked, for somebody to look through", async () => {
    const seller = vi.fn();
    const { container } = show("seller", { sellerId: "", on: { seller } });
    const form = await screen.findByRole("form", { name: "Who sells" });
    expect(within(form).getByText(/^This is what the setup asked/)).toBeInTheDocument();
    expect(within(form).getByLabelText("Legal name")).toHaveValue("Ada Hosting GmbH");
    expect(within(form).getByLabelText("Country")).toHaveValue("DE");
    await expectAccessible(container);
    type(form, "Street and number", "Musterstraße 1");
    type(form, "Postcode", "10115");
    type(form, "City", "Berlin");
    type(form, "IBAN or account number", "DE89 3704 0044 0532 0130 00");
    fireEvent.click(within(form).getByRole("button", { name: "Save who sells" }));
    expect(await screen.findByText("Saved.")).toBeInTheDocument();
    const r = seller.mock.calls[0]?.[0] as SaveSellerRequest;
    expect(r.seller?.address).toMatchObject({
      lines: ["Musterstraße 1"],
      postcode: "10115",
      city: "Berlin",
      country: "DE",
    });
    expect(r.seller?.bank?.number).toBe("DE89 3704 0044 0532 0130 00");
    // It shows what was made of it, and that it is saved until something changes.
    const again = screen.getByRole("form", { name: "Who sells" });
    const account = await within(again).findByDisplayValue("DE89370400440532013000");
    expect(within(again).queryByText(/^This is what the setup asked/)).toBeNull();
    expect(screen.getByText("Saved.")).toBeInTheDocument();
    fireEvent.change(account, { target: { value: "" } });
    await waitFor(() => expect(screen.queryByText("Saved.")).toBeNull());
  });

  it("tells the products' page that nobody looked through it yet", async () => {
    show(undefined, { sellerId: "" });
    expect(await screen.findByText(/^Nobody has looked through/)).toBeInTheDocument();
  });

  it("says what is wrong, and lets those who only read look", async () => {
    show("seller", {
      on: {
        seller: () => {
          throw new ConnectError("the IBAN is not right", Code.InvalidArgument);
        },
      },
    });
    const form = await screen.findByRole("form", { name: "Who sells" });
    fireEvent.click(within(form).getByRole("button", { name: "Save who sells" }));
    expect(await screen.findByText(/IBAN is not right/)).toBeInTheDocument();
  });

  it("is read-only without the permission", async () => {
    show("seller", { canManage: false });
    const form = await screen.findByRole("form", { name: "Who sells" });
    expect(within(form).getByLabelText("Legal name")).toBeDisabled();
    expect(within(form).queryByRole("button", { name: "Save who sells" })).toBeNull();
  });
});

it("says so when there is no such section", async () => {
  show("coupons");
  expect(await screen.findByText("There is no such section.")).toBeInTheDocument();
});

describe("products in two languages", () => {
  const words = [{ language: "de", name: "Kleines Hosting", description: "Für eine Website." }];

  it("shows the German name, and keeps or takes it away", async () => {
    const updates: UpdateProductRequest[] = [];
    const both = clone(ProductSchema, small);
    both.language = "en";
    both.words = create(ProductSchema, { words }).words;
    show(undefined, { products: [both], on: { update: (r) => updates.push(r) } });
    expect(await screen.findByText("Kleines Hosting")).toHaveAttribute("lang", "de");
    fireEvent.click(screen.getByRole("button", { name: "Change Small hosting" }));
    const form = within(screen.getByRole("form", { name: "Change Small hosting" }));
    expect(form.getByLabelText("Name in German")).toHaveValue("Kleines Hosting");
    fireEvent.change(form.getByLabelText("Name in German"), { target: { value: "Klein" } });
    fireEvent.click(form.getByRole("button", { name: "Save product" }));
    await waitFor(() => expect(updates).toHaveLength(1));
    expect(updates[0]?.details?.words).toMatchObject([
      { language: "de", name: "Klein", description: "Für eine Website." },
    ]);

    fireEvent.click(await screen.findByRole("button", { name: "Change Small hosting" }));
    const again = within(screen.getByRole("form", { name: "Change Small hosting" }));
    for (const label of ["Name in German", "Description in German"]) {
      fireEvent.change(again.getByLabelText(label), { target: { value: " " } });
    }
    fireEvent.click(again.getByRole("button", { name: "Save product" }));
    await waitFor(() => expect(updates).toHaveLength(2));
    expect(updates[1]?.details?.words).toEqual([]);
  });

  it("asks for English beside a product that is described in German", async () => {
    const german = clone(ProductSchema, small);
    german.language = "de";
    show(undefined, { products: [german] });
    fireEvent.click(await screen.findByRole("button", { name: "Change Small hosting" }));
    const form = within(screen.getByRole("form", { name: "Change Small hosting" }));
    expect(form.getByLabelText("Name in English")).toHaveValue("");
    expect(form.queryByLabelText("Name in German")).toBeNull();
  });
});
